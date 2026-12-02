package editorial

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCleanContributors(t *testing.T) {
	got := CleanContributors([]Contributor{
		{Name: " Ola Nordmann ", MemberUID: " 00000000-0000-4000-8000-000000090001 "},
		{Name: " ", MemberUID: "00000000-0000-4000-8000-000000090002"},
		{Name: "Ola"},
	})
	assert.Equal(t, []Contributor{{"Ola Nordmann", "00000000-0000-4000-8000-000000090001"}, {"Ola", ""}}, got)
	assert.Empty(t, CleanContributors(nil))
}

func TestMatchesWords(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		want        bool
	}{
		{"Ola Nordmann", "ola", true},
		{"Ola Nordmann", "nor ola", true},
		{"Ola Nordmann", "la", false},
		{"Ola Nordmann", "ola x", false},
		{"Kari Nordmann-Berg", "berg", true},
		{"K. Nordmann", "k", true},
		{"Åse Ødegård", "åse øde", true},
		{"Åse Ødegård", "ase", false},
		{"Øystein", "o", false},
	} {
		assert.Equal(t, tc.want, matchesWords(tc.name, tc.query), "%q in %q", tc.query, tc.name)
	}
}

func TestLikelySameName(t *testing.T) {
	for _, tc := range []struct {
		member, name string
		want         bool
	}{
		{"Kåre Johan Smith", "Kåre J. Smith", true},
		{"Kåre Smith", "kåre smith", true},
		{"Kåre Smithson", "Kåre Smith", false},
		{"Kåre Smith", "Kåre", false},
		{"Kari Nordmann-Berg", "Kari Berg", true},
		{"Kari Nordmann", "Ola Nordmann", false},
		{"Kari Nordmann", "", false},
	} {
		assert.Equal(t, tc.want, LikelySameName(tc.member, tc.name), "%q as %q", tc.name, tc.member)
	}
}

func TestSearchTerms(t *testing.T) {
	assert.Equal(t, "Kåre Smith", SearchTerms(" Kåre J. Smith "))
	assert.Equal(t, "Kari Nordmann Berg", SearchTerms("Kari Nordmann-Berg"))
	assert.Equal(t, "", SearchTerms("K."))
	assert.Equal(t, "", SearchTerms("Ola"), "one word")
}
