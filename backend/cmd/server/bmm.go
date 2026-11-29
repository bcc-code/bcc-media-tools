package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bcc-code/bcc-media-flows/languages"
	"github.com/samber/lo"

	"connectrpc.com/connect"
	"github.com/go-resty/resty/v2"
	"golang.org/x/oauth2"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type BMMApi struct {
	client *resty.Client
}

// NewBMMApi: every request carries a token from tokens.
func NewBMMApi(tokens oauth2.TokenSource) *BMMApi {
	client := resty.NewWithClient(oauth2.NewClient(context.Background(), tokens)).
		SetHeader("Accept-Language", "nb")
	return &BMMApi{client: client}
}

// bmmURL is path in the environment's BMM API. Per request rather than the
// client's BaseURL, which concurrent requests for other environments share.
func bmmURL(env apiv1.BmmEnvironment, path string) string {
	base := os.Getenv("BMM_BASE_URL")
	if env == apiv1.BmmEnvironment_Integration {
		base = os.Getenv("BMM_INT_BASE_URL")
	}
	return strings.TrimRight(base, "/") + path
}

type bmmYear struct {
	Year  uint32 `json:"year"`
	Count uint32 `json:"count"`
}

func (a BMMApi) GetYears(_ context.Context, req *connect.Request[apiv1.GetYearsRequest]) (*connect.Response[apiv1.GetYearsResponse], error) {
	if _, err := requirePerm(req, (*apiv1.Permissions).CanUpload); err != nil {
		return nil, err
	}

	var years []bmmYear
	if _, err := a.client.R().SetResult(&years).Get(bmmURL(req.Msg.Environment, "/facets/album_published/years")); err != nil {
		return nil, err
	}

	out := &apiv1.GetYearsResponse{
		Data: make(map[uint32]*apiv1.BMMYear),
	}
	for _, y := range years {
		out.Data[y.Year] = &apiv1.BMMYear{
			Year:  y.Year,
			Count: y.Count,
		}
	}

	return connect.NewResponse(out), nil
}

type Meta struct {
	ContainedTypes []string  `json:"contained_types"`
	IsVisible      bool      `json:"is_visible"`
	ModifiedAt     time.Time `json:"modified_at"`
	ModifiedBy     string    `json:"modified_by"`
}

type BMMItem struct {
	Meta      Meta        `json:"_meta"`
	BmmID     interface{} `json:"bmm_id"`
	Cover     string      `json:"cover"`
	ID        int         `json:"id"`
	Languages []string    `json:"languages"`
	//ParentID    interface{} `json:"parent_id"`
	PublishedAt            time.Time `json:"published_at"`
	Tags                   []string  `json:"tags"`
	Language               string    `json:"language"`
	Title                  string    `json:"title"`
	Type                   string    `json:"type"`
	Tracks                 []BMMItem `json:"children"`
	TranscriptionLanguages []string  `json:"transcription_languages"`
	HasTranscription       bool      `json:"has_transcription"`
}
type BMMApiOverview struct {
	Name      string   `json:"name"`
	Languages []string `json:"languages"`
}

func (a BMMApi) GetAlbums(_ context.Context, req *connect.Request[apiv1.GetAlbumsRequest]) (*connect.Response[apiv1.AlbumsList], error) {
	if _, err := requirePerm(req, (*apiv1.Permissions).CanUpload); err != nil {
		return nil, err
	}

	var albums []BMMItem
	if _, err := a.client.R().SetResult(&albums).Get(bmmURL(req.Msg.Environment, fmt.Sprintf("/album/published/%d/", req.Msg.Year))); err != nil {
		return nil, err
	}

	out := &apiv1.AlbumsList{
		Albums: make([]*apiv1.Album, len(albums)),
	}
	for i, a := range albums {
		out.Albums[i] = &apiv1.Album{
			Id:        strconv.Itoa(a.ID),
			Title:     a.Title,
			Languages: a.Languages,
			Cover:     a.Cover,
		}
	}

	return connect.NewResponse(out), nil
}

func (a BMMApi) GetAlbumTracks(_ context.Context, req *connect.Request[apiv1.GetAlbumTracksRequest]) (*connect.Response[apiv1.TracksList], error) {
	permissions, err := requirePerm(req, (*apiv1.Permissions).CanUpload)
	if err != nil {
		return nil, err
	}

	var album BMMItem
	if _, err := a.client.R().SetResult(&album).Get(bmmURL(req.Msg.Environment, "/album/"+req.Msg.AlbumId)); err != nil {
		return nil, err
	}
	return connect.NewResponse(bmmTracksToProto(album.Tracks, permissions)), nil
}

func (a BMMApi) GetPodcastTracks(_ context.Context, req *connect.Request[apiv1.GetPodcastTracksRequest]) (*connect.Response[apiv1.TracksList], error) {
	permissions, err := requirePerm(req, (*apiv1.Permissions).CanUpload)
	if err != nil {
		return nil, err
	}

	var tracks []BMMItem
	path := fmt.Sprintf("/track?tags=%s&size=%d&unpublished=show", url.QueryEscape(req.Msg.PodcastTag), req.Msg.Limit)
	if _, err := a.client.R().SetResult(&tracks).Get(bmmURL(req.Msg.Environment, path)); err != nil {
		return nil, err
	}
	return connect.NewResponse(bmmTracksToProto(tracks, permissions)), nil
}

// bmmTracksToProto lists the tracks with the languages the user may upload.
func bmmTracksToProto(tracks []BMMItem, permissions *apiv1.Permissions) *apiv1.TracksList {
	out := &apiv1.TracksList{}
	for _, track := range tracks {
		out.Tracks = append(out.Tracks, &apiv1.BMMTrack{
			Id:                strconv.Itoa(track.ID),
			Title:             track.Title,
			PublishedAt:       timestamppb.New(track.PublishedAt),
			Languages:         languageListToApi(lo.Intersect(track.Languages, permissions.GetBmm().GetLanguages())),
			HasTranscriptions: track.HasTranscription,
			Transcriptions:    languageListToApi(track.TranscriptionLanguages),
		})
	}
	return out
}

func languageListToApi(languages []string) *apiv1.LanguageList {
	languagesOut := &apiv1.LanguageList{}

	for _, l := range languages {
		languagesOut.Languages = append(languagesOut.Languages, &apiv1.Language{Code: l, IconFile: IconForLang(l)})
	}

	sort.Sort(languagesOut)
	return languagesOut
}

func (a BMMApi) GetLanguages(_ context.Context, req *connect.Request[apiv1.GetAvailableLanguagesRequest]) (*connect.Response[apiv1.LanguageList], error) {
	var overview BMMApiOverview
	if _, err := a.client.R().SetResult(&overview).Get(bmmURL(req.Msg.Environment, "/")); err != nil {
		return nil, err
	}
	return connect.NewResponse(languageListToApi(overview.Languages)), nil
}

func (a BMMApi) GetBMMTranscription(_ context.Context, req *connect.Request[apiv1.GetBMMTranscriptionRequest]) (*connect.Response[apiv1.Transcription], error) {
	if _, err := strconv.ParseInt(req.Msg.BmmId, 10, 64); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("bmm id: %w", err))
	}
	lang, err := languages.ParseLanguageCode(req.Msg.Language)
	if err != nil {
		return nil, err
	}

	var segments []*apiv1.Segments
	path := fmt.Sprintf("/track/%s/transcription/%s?unpublished=show", req.Msg.BmmId, lang.BMMLanguageCode)
	res, err := a.client.R().SetResult(&segments).Get(bmmURL(req.Msg.Environment, path))
	if err != nil {
		return nil, err
	}
	if res.StatusCode() != http.StatusOK {
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("bmm transcription: unexpected status %s", res.Status()))
	}
	return connect.NewResponse(&apiv1.Transcription{Segments: segments}), nil
}
