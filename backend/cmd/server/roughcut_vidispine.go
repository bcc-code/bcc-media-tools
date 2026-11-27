package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
)

// Writing a cut to Mediabanken, as tested on the sandbox (plan §9):
//
//  1. POST /import/placeholder?container=1 with a MetadataDocument (group
//     "Sequence", field "title"). Without container=1 Vidispine refuses an
//     item with no components. Sent with RunAs so the person who saved is
//     the item's creator in Cantemo.
//  2. PUT /item/{id}/sequence/vidispine with the SequenceDocument. A second
//     PUT replaces the sequence in place.
//
// Vidispine links each source item to the cut itself when the sequence is
// written. Never add relations by hand: they break the Cantemo display, and
// Cantemo's own relations copy metadata.

// errItemNotFound is returned when the item to write to no longer exists.
var errItemNotFound = errors.New("item not found")

// sequenceWriter creates sequence items and writes cuts to them.
type sequenceWriter interface {
	// CreateSequenceItem creates an empty sequence item as runAs (a
	// Vidispine username; "" for the service account) and returns its id.
	CreateSequenceItem(ctx context.Context, title, runAs string) (string, error)
	// SetSequenceTitle changes the title of an existing sequence item.
	SetSequenceTitle(ctx context.Context, vxID, title string) error
	// PutSequence writes (or replaces) the item's sequence.
	PutSequence(ctx context.Context, vxID string, doc []byte) error
}

// errRunAsRefused is returned when Vidispine does not accept the RunAs user
// (unknown, or not allowed to create items).
var errRunAsRefused = errors.New("runas user refused")

type restSequenceWriter struct{ rest *resty.Client }

func newSequenceWriter(baseURL, username, password string) sequenceWriter {
	rest := resty.New().
		SetBaseURL(strings.TrimRight(baseURL, "/")).
		SetBasicAuth(username, password).
		SetTimeout(60 * time.Second).
		SetDisableWarn(true)
	return restSequenceWriter{rest: rest}
}

// sequenceMetadataDocument is the item metadata of a cut: the Sequence group
// and its title, the same as Cantemo's own editor writes.
type sequenceMetadataDocument struct {
	XMLName  xml.Name             `xml:"http://xml.vidispine.com/schema/vidispine MetadataDocument"`
	Group    string               `xml:"group"`
	Timespan sequenceMetadataSpan `xml:"timespan"`
}

type sequenceMetadataSpan struct {
	Start  string    `xml:"start,attr"`
	End    string    `xml:"end,attr"`
	Fields []mdField `xml:"field"`
}

func sequenceMetadata(title string) ([]byte, error) {
	b, err := xml.Marshal(sequenceMetadataDocument{
		Group: "Sequence",
		Timespan: sequenceMetadataSpan{
			Start:  "-INF",
			End:    "+INF",
			Fields: []mdField{{Name: "title", Values: []string{title}}},
		},
	})
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

func (w restSequenceWriter) CreateSequenceItem(ctx context.Context, title, runAs string) (string, error) {
	body, err := sequenceMetadata(title)
	if err != nil {
		return "", err
	}
	r := w.rest.R().SetContext(ctx).
		SetHeader("Content-Type", "application/xml").
		SetHeader("Accept", "application/xml").
		SetBody(body)
	if runAs != "" {
		r.SetHeader("RunAs", runAs)
	}
	resp, err := r.Post("/import/placeholder?container=1")
	if err != nil {
		return "", fmt.Errorf("create sequence item: %w", err)
	}
	// 401: no such user. 403: the user may not create items. Either way the
	// caller falls back to the service account.
	if runAs != "" && (resp.StatusCode() == http.StatusUnauthorized || resp.StatusCode() == http.StatusForbidden) {
		return "", fmt.Errorf("create sequence item as %s: %w: %s", runAs, errRunAsRefused, resp.String())
	}
	if !resp.IsSuccess() {
		return "", fmt.Errorf("create sequence item: %s: %s", resp.Status(), resp.String())
	}
	var item struct {
		ID string `xml:"id,attr"`
	}
	if err := xml.Unmarshal(resp.Body(), &item); err != nil || item.ID == "" {
		return "", fmt.Errorf("create sequence item: no id in response: %s", resp.String())
	}
	return item.ID, nil
}

func (w restSequenceWriter) SetSequenceTitle(ctx context.Context, vxID, title string) error {
	body, err := sequenceMetadata(title)
	if err != nil {
		return err
	}
	resp, err := w.rest.R().SetContext(ctx).
		SetHeader("Content-Type", "application/xml").
		SetHeader("Accept", "application/xml").
		SetPathParam("id", vxID).
		SetBody(body).
		Put("/item/{id}/metadata")
	if err != nil {
		return fmt.Errorf("set title of %s: %w", vxID, err)
	}
	if resp.StatusCode() == http.StatusNotFound {
		return fmt.Errorf("set title of %s: %w", vxID, errItemNotFound)
	}
	if !resp.IsSuccess() {
		return fmt.Errorf("set title of %s: %s: %s", vxID, resp.Status(), resp.String())
	}
	return nil
}

func (w restSequenceWriter) PutSequence(ctx context.Context, vxID string, doc []byte) error {
	resp, err := w.rest.R().SetContext(ctx).
		SetHeader("Content-Type", "application/xml").
		SetHeader("Accept", "application/xml").
		SetPathParam("id", vxID).
		SetBody(doc).
		Put("/item/{id}/sequence/vidispine")
	if err != nil {
		return fmt.Errorf("write sequence to %s: %w", vxID, err)
	}
	if resp.StatusCode() == http.StatusNotFound {
		return fmt.Errorf("write sequence to %s: %w", vxID, errItemNotFound)
	}
	if !resp.IsSuccess() {
		return fmt.Errorf("write sequence to %s: %s: %s", vxID, resp.Status(), resp.String())
	}
	return nil
}

// cantemoUsers finds a person's Cantemo (= Vidispine) username. Usernames are
// not emails, and Vidispine users carry no email, so we ask Cantemo.
type cantemoUsers interface {
	// UsernameByEmail returns the username of the one user with this email;
	// ok is false when no user, or more than one, has it.
	UsernameByEmail(ctx context.Context, email string) (username string, ok bool, err error)
}

type restCantemoUsers struct{ rest *resty.Client }

func newCantemoUsers(baseURL, token string) cantemoUsers {
	rest := resty.New().
		SetBaseURL(strings.TrimRight(baseURL, "/")).
		SetHeader("Auth-Token", token).
		SetHeader("Accept", "application/json").
		SetTimeout(30 * time.Second).
		SetDisableWarn(true)
	return restCantemoUsers{rest: rest}
}

type cantemoUser struct {
	Username string `json:"username"`
	Email    string `json:"email"`
}

func (c restCantemoUsers) UsernameByEmail(ctx context.Context, email string) (string, bool, error) {
	if email == "" {
		return "", false, nil
	}
	resp, err := c.rest.R().SetContext(ctx).
		SetQueryParam("search", email).
		SetQueryParam("search_fields", "email").
		Get("/API/v2/users/")
	if err != nil {
		return "", false, fmt.Errorf("search cantemo users: %w", err)
	}
	if !resp.IsSuccess() {
		return "", false, fmt.Errorf("search cantemo users: %s", resp.Status())
	}
	users, err := parseCantemoUsers(resp.Body())
	if err != nil {
		return "", false, err
	}
	username, ok := pickUserByEmail(users, email)
	return username, ok, nil
}

// parseCantemoUsers reads Cantemo's {"users": [...], "total": n}.
func parseCantemoUsers(body []byte) ([]cantemoUser, error) {
	var res struct {
		Users []cantemoUser `json:"users"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("search cantemo users: unexpected response: %w", err)
	}
	return res.Users, nil
}

// pickUserByEmail returns the username only when exactly one user has this
// exact email: the search also matches parts of emails, and on the sandbox
// some emails are on two users.
func pickUserByEmail(users []cantemoUser, email string) (string, bool) {
	var found []string
	for _, u := range users {
		if u.Username != "" && strings.EqualFold(strings.TrimSpace(u.Email), strings.TrimSpace(email)) {
			found = append(found, u.Username)
		}
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}
