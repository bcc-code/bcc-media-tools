package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"bcc-media-tools/members"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/bcc-code/mediabank-bridge/log"
	"golang.org/x/sync/errgroup"
)

const (
	maxSuggestNames      = 100
	maxSuggestedPerName  = 5
	memberSuggestionsTTL = 10 * time.Minute
	// Members searches at once for one request
	suggestConcurrency = 4
)

// memberSuggestions keeps the likely people Members found per name for a
// while, as a page asks again after each Playout sync. nil keeps nothing.
type memberSuggestions struct {
	mu     sync.Mutex
	byName map[string]memberSuggestion
}

type memberSuggestion struct {
	people []members.Person
	at     time.Time
}

func newMemberSuggestions() *memberSuggestions {
	return &memberSuggestions{byName: map[string]memberSuggestion{}}
}

func (s *memberSuggestions) get(key string) ([]members.Person, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.byName[key]
	if !ok || time.Since(found.at) > memberSuggestionsTTL {
		return nil, false
	}
	return found.people, true
}

func (s *memberSuggestions) put(key string, people []members.Person) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.byName {
		if time.Since(v.at) > memberSuggestionsTTL {
			delete(s.byName, k)
		}
	}
	s.byName[key] = memberSuggestion{people: people, at: time.Now()}
}

// nameKey is a name compared ignoring case and spacing.
func nameKey(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(name)), " ")
}

// SuggestMembers finds the likely people for contributor names linked to no
// one, such as speakers Playout sent without a member uid: people editors have
// linked under that name before, else Members' people of a likely same name.
// Nothing is linked: an editor picks.
func (e EditorialAPI) SuggestMembers(ctx context.Context, req *connect.Request[apiv1.SuggestMembersRequest]) (*connect.Response[apiv1.SuggestMembersResponse], error) {
	email, err := requireEditorial(req, apiv1.EditorialEditor)
	if err != nil {
		return nil, err
	}
	if !PermissionsForEmail(email).CanLookUpMembers() {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not authorized: needs the members permission"))
	}

	// the names once each, as first given
	var names, keys []string
	seen := map[string]bool{}
	for _, n := range req.Msg.GetNames() {
		n = strings.TrimSpace(n)
		key := nameKey(n)
		if key == "" || seen[key] {
			continue
		}
		if len(names) == maxSuggestNames {
			break
		}
		seen[key] = true
		names = append(names, n)
		keys = append(keys, key)
	}

	date := today()
	if id := req.Msg.GetSessionId(); id != "" {
		if sess, err := e.queries.GetSession(ctx, id); err == nil {
			date = e.recordingDate(sess)
		}
	}

	linked, err := e.queries.ListLinkedContributors(ctx)
	if err != nil {
		return nil, editorialErr(err)
	}

	found := make([][]*apiv1.Member, len(names))
	var unlinked []int
	for i, name := range names {
		have := map[string]bool{}
		for _, c := range linked {
			if !have[c.MemberUID.String] && (nameKey(c.Name) == keys[i] || editorial.LikelySameName(c.Name, name)) {
				have[c.MemberUID.String] = true
				found[i] = append(found[i], &apiv1.Member{MemberUid: c.MemberUID.String, DisplayName: c.Name})
			}
		}
		if len(found[i]) == 0 {
			unlinked = append(unlinked, i)
		}
	}

	// people as Members just sent them
	known := map[string]members.Person{}
	if e.members != nil {
		people := make([][]members.Person, len(names))
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(suggestConcurrency)
		for _, i := range unlinked {
			g.Go(func() error {
				people[i] = e.likelyMembers(gctx, names[i], keys[i])
				return nil
			})
		}
		_ = g.Wait()
		for _, i := range unlinked {
			for _, p := range people[i] {
				known[p.UID] = p
				found[i] = append(found[i], &apiv1.Member{MemberUid: p.UID, DisplayName: p.DisplayName})
			}
		}
	}

	res := &apiv1.SuggestMembersResponse{}
	var all []*apiv1.Member
	for i, list := range found {
		if len(list) == 0 {
			continue
		}
		list = list[:min(len(list), maxSuggestedPerName)]
		all = append(all, list...)
		res.Suggestions = append(res.Suggestions, &apiv1.MemberSuggestion{Name: names[i], Members: list})
	}
	e.setDetails(ctx, all, known, date)
	return connect.NewResponse(res), nil
}

// likelyMembers searches Members for name and keeps the people of a likely
// same name; none when Members fails, which isn't kept.
func (e EditorialAPI) likelyMembers(ctx context.Context, name, key string) []members.Person {
	if people, ok := e.suggestions.get(key); ok {
		return people
	}
	query := editorial.SearchTerms(name)
	if utf8.RuneCountInString(query) < 2 {
		return nil
	}
	results, err := e.members.Search(ctx, query, maxSuggestedPerName*2)
	if err != nil {
		log.L.Warn().Err(err).Msg("member search failed")
		return nil
	}
	var people []members.Person
	for _, p := range results {
		if editorial.LikelySameName(p.DisplayName, name) {
			people = append(people, p)
		}
	}
	e.suggestions.put(key, people)
	return people
}
