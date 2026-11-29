package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/members"
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func suggestMembers(t *testing.T, api *EditorialAPI, sessionID string, names ...string) (map[string][]*apiv1.Member, error) {
	t.Helper()
	res, err := api.SuggestMembers(context.Background(), connect.NewRequest(&apiv1.SuggestMembersRequest{Names: names, SessionId: sessionID}))
	if err != nil {
		return nil, err
	}
	out := map[string][]*apiv1.Member{}
	for _, s := range res.Msg.Suggestions {
		out[s.Name] = s.Members
	}
	return out, nil
}

func TestSuggestMembers(t *testing.T) {
	api := newTestEditorialAPI(t)
	fake := &fakeMembers{
		byQuery: map[string][]members.Person{
			"Kåre Smith": {
				{UID: uid(90010), DisplayName: "Kåre Johan Smith", Church: "Oslo", BirthDate: time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)},
				{UID: uid(90011), DisplayName: "Kåre Smithson"},
			},
			"Per Hansen": {{UID: uid(90012), DisplayName: "Per Hansen Berg"}},
		},
	}
	api.members = fake
	sess := createTestSession(t, api, "VX-1", "stream")
	saveTestSession(t, api, sess.Id, "t", []*apiv1.EditorialMarker{
		{ContributorList: []*apiv1.EditorialContributor{{Name: "Kari Nordmann", MemberUid: uid(90002)}, {Name: "Kari Typed"}}},
	})

	got, err := suggestMembers(t, api, sess.Id, "Kåre J. Smith", " kåre  j. smith", "KARI NORDMANN", "Per Hansen", "Ola", "Kari Typed", "")
	require.NoError(t, err)

	require.Len(t, got["Kåre J. Smith"], 1, "Smithson isn't a likely same name; the second spelling is the same name")
	assert.Equal(t, uid(90010), got["Kåre J. Smith"][0].MemberUid)
	assert.Equal(t, "Kåre Johan Smith", got["Kåre J. Smith"][0].DisplayName)
	assert.Equal(t, "Oslo", got["Kåre J. Smith"][0].Church)
	assert.NotZero(t, got["Kåre J. Smith"][0].Age)

	require.Len(t, got["KARI NORDMANN"], 1, "a person linked under that name before")
	assert.Equal(t, uid(90002), got["KARI NORDMANN"][0].MemberUid)

	assert.Len(t, got["Per Hansen"], 1, "a middle name of Members' is fine")
	assert.NotContains(t, got, "Ola", "one word is too little to go on")
	assert.NotContains(t, got, "Kari Typed", "typed-in names aren't linked to anyone")
	assert.Len(t, got, 3)
	assert.ElementsMatch(t, []string{"Kåre Smith", "Per Hansen", "Kari Typed"}, fake.queries, "initials left out, linked names not searched, one word not searched")

	fake.queries = nil
	_, err = suggestMembers(t, api, "", "Kåre J. Smith")
	require.NoError(t, err)
	assert.Empty(t, fake.queries, "Members' answer is kept a while")

	log.ConfigureGlobalLogger(zerolog.Disabled) // the failure is logged
	fake.err = errors.New("members down")
	api.suggestions = newMemberSuggestions()
	got, err = suggestMembers(t, api, "", "Per Hansen", "Kari Nordmann")
	require.NoError(t, err)
	assert.Equal(t, []string{"Kari Nordmann"}, names(got["Kari Nordmann"]), "linked people still found")
	assert.NotContains(t, got, "Per Hansen")
}

func TestSuggestMembersNeedsEditorAndMembers(t *testing.T) {
	api := newTestEditorialAPI(t)
	api.members = &fakeMembers{}

	for _, perms := range []string{`{"enabled":true,"members":true}`, `{"editor":true}`} {
		actAs(t, perms)
		_, err := suggestMembers(t, api, "", "Ola Nordmann")
		assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), perms)
	}

	actAs(t, `{"editor":true,"members":true}`)
	got, err := suggestMembers(t, api, "", "Ola Nordmann")
	require.NoError(t, err)
	assert.Equal(t, []string{"Ola Nordmann"}, names(got["Ola Nordmann"]))
}
