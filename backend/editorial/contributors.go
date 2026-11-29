package editorial

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Contributor is one of a marker's contributors. MemberUID is the BCC Members
// uid (a UUID); empty when typed in.
type Contributor struct {
	Name      string
	MemberUID string
}

// MarkerRow is a marker with its contributors. Reassign Contributors, never
// change it in place: row copies share the slice.
type MarkerRow struct {
	Marker
	Contributors []Contributor
}

func (m MarkerRow) Equal(o MarkerRow) bool {
	return m.Marker == o.Marker && slices.Equal(m.Contributors, o.Contributors)
}

// ContributorString is the names joined with ", ", as the Excel export shows
// them.
func (m MarkerRow) ContributorString() string {
	return strings.Join(ContributorNames(m.Contributors), ", ")
}

// ListMarkerRows returns a session's markers in order, with their contributors.
func (q *Queries) ListMarkerRows(ctx context.Context, sessionID string) ([]MarkerRow, error) {
	markers, err := q.ListMarkersForSession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("editorial: list markers: %w", err)
	}
	contributors, err := q.ListContributorsForSession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("editorial: list contributors: %w", err)
	}
	byMarker := map[string][]Contributor{}
	for _, c := range contributors {
		byMarker[c.MarkerID] = append(byMarker[c.MarkerID], Contributor{Name: c.Name, MemberUID: c.MemberUID.String})
	}
	rows := make([]MarkerRow, len(markers))
	for i, m := range markers {
		rows[i] = MarkerRow{Marker: m, Contributors: byMarker[m.ID]}
	}
	return rows, nil
}

// InsertContributors stores a marker's contributors; it has none stored yet.
func (q *Queries) InsertContributors(ctx context.Context, markerID string, list []Contributor) error {
	for i, c := range list {
		if err := q.InsertMarkerContributor(ctx, InsertMarkerContributorParams{
			MarkerID:  markerID,
			Position:  int64(i),
			Name:      c.Name,
			MemberUID: sql.NullString{String: c.MemberUID, Valid: c.MemberUID != ""},
		}); err != nil {
			return fmt.Errorf("editorial: insert contributor: %w", err)
		}
	}
	return nil
}

// CleanContributors trims the names and member IDs and drops blank names.
func CleanContributors(list []Contributor) []Contributor {
	var out []Contributor
	for _, c := range list {
		if name := strings.TrimSpace(c.Name); name != "" {
			out = append(out, Contributor{Name: name, MemberUID: strings.TrimSpace(c.MemberUID)})
		}
	}
	return out
}

// SearchLinkedContributors returns the contributors picked from Members whose
// names match query, most used first. Each person comes once per name they
// were saved with.
func (q *Queries) SearchLinkedContributors(ctx context.Context, query string) ([]Contributor, error) {
	linked, err := q.ListLinkedContributors(ctx)
	if err != nil {
		return nil, fmt.Errorf("editorial: list linked contributors: %w", err)
	}
	var out []Contributor
	for _, c := range linked {
		if matchesWords(c.Name, query) {
			out = append(out, Contributor{Name: c.Name, MemberUID: c.MemberUID.String})
		}
	}
	return out, nil
}

// matchesWords reports whether each word of query starts a word of name,
// ignoring case: "ola nor" finds "Ola Nordmann-Berg".
func matchesWords(name, query string) bool {
	words := nameWords(strings.ToLower(name))
	return !slices.ContainsFunc(nameWords(strings.ToLower(query)), func(typed string) bool {
		return !slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, typed) })
	})
}

// nameWords splits at spaces, hyphens and dots ("kari nordmann-berg").
func nameWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == '-' || r == '.'
	})
}

func ContributorNames(list []Contributor) []string {
	names := make([]string, len(list))
	for i, c := range list {
		names[i] = c.Name
	}
	return names
}

// LikelySameName reports whether a member named memberName is likely the
// person given as name, by Playout or by hand: name has two words or more,
// each starts a word of memberName, and its last word, the surname, is one of
// them whole. "Kåre J. Smith" is likely "Kåre Johan Smith", not "Kåre Smithson".
func LikelySameName(memberName, name string) bool {
	given := nameWords(strings.ToLower(name))
	if len(given) < 2 || !matchesWords(memberName, name) {
		return false
	}
	return slices.Contains(nameWords(strings.ToLower(memberName)), given[len(given)-1])
}

// SearchTerms is name for a Members search: its words without initials,
// which a search may not match ("Kåre J. Smith" → "Kåre Smith"). Empty for
// one word, which LikelySameName finds too little to go on.
func SearchTerms(name string) string {
	words := nameWords(name)
	if len(words) < 2 {
		return ""
	}
	var out []string
	for _, w := range words {
		if utf8.RuneCountInString(w) > 1 {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}
