package main

import (
	"bcc-media-tools/api/v1/apiv1connect"
	"bcc-media-tools/bmm"
	"bcc-media-tools/editorial"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"bcc-media-tools/playout"
	"github.com/bcc-code/bcc-media-flows/services/cantemo"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/rs/zerolog"

	"github.com/joho/godotenv"
	"go.temporal.io/sdk/client"

	connectcors "connectrpc.com/cors"

	"github.com/rs/cors"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

var staticFilePath = "/static/"

type ApiServer struct {
	PermissionsAPI
	BMMApi
	TranscriptionAPI
	ShortsAPI
	ExportAPI
	CantemoAPI
	VaultAPI
	EditorialAPI
	LiveIngestAPI
}

func withCORS(connectHandler http.Handler) http.Handler {
	c := cors.New(cors.Options{
		AllowedOrigins: []string{"*"}, // replace with your domain
		AllowedMethods: connectcors.AllowedMethods(),
		AllowedHeaders: connectcors.AllowedHeaders(),
		ExposedHeaders: connectcors.ExposedHeaders(),
		MaxAge:         7200, // 2 hours in seconds
	})
	return c.Handler(connectHandler)
}

func main() {
	_ = godotenv.Load()

	log.ConfigureGlobalLogger(zerolog.DebugLevel)

	if os.Getenv("DEBUG_AUTH_EMAIL") != "" {
		fmt.Printf("DEBUG_AUTH_EMAIL: %s\n", os.Getenv("DEBUG_AUTH_EMAIL"))
	}

	temporalClient, err := client.Dial(client.Options{
		HostPort:  os.Getenv("TEMPORAL_HOST_PORT"),
		Namespace: os.Getenv("TEMPORAL_NAMESPACE"),
	})
	if err != nil {
		panic(err)
	}

	tempPath := os.Getenv("TEMP_PATH")
	if tempPath == "" {
		tempPath = os.TempDir()
		log.L.Debug().Str("temp_path", tempPath).Msg("TEMP_PATH not set, using random path")
	}

	vsURL, vsUser, vsPassword := os.Getenv("VIDISPINE_BASE_URL"), os.Getenv("VIDISPINE_USERNAME"), os.Getenv("VIDISPINE_PASSWORD")
	vidispineClient := vsapi.NewClient(vidispineConfig{baseURL: vsURL, username: vsUser, password: vsPassword})
	vidispineRest := newVidispineRest(vsURL, vsUser, vsPassword)

	cantemoToken := os.Getenv("CANTEMO_TOKEN")
	cantemoClient := cantemo.NewClient(cantemoConfig{url: os.Getenv("CANTEMO_URL"), token: cantemoToken})
	playoutClient := playout.NewClient(
		os.Getenv("PLAYOUT_API_URL"),
		os.Getenv("PLAYOUT_API_KEY"),
		os.Getenv("PLAYOUT_TENANT_ID"),
	)
	bmmTokens := bmm.TokenSource(
		os.Getenv("BMM_AUTH0_BASE_URL"),
		os.Getenv("BMM_CLIENT_ID"),
		os.Getenv("BMM_CLIENT_SECRET"),
		os.Getenv("BMM_AUDIENCE"),
	)

	editorialDBPath := os.Getenv("EDITORIAL_DB_PATH")
	if editorialDBPath == "" {
		editorialDBPath = filepath.Join(os.Getenv("CONFIG_ROOT"), "editorial.db")
	}
	editorialDB, err := editorial.Open(editorialDBPath)
	if err != nil {
		panic(err)
	}
	defer editorialDB.Close()

	api := &ApiServer{
		BMMApi:           *NewBMMApi(os.Getenv("BMM_BASE_URL"), bmmTokens),
		TranscriptionAPI: TranscriptionAPI{cantemoClient: cantemoClient, temporalClient: temporalClient},
		ShortsAPI:        ShortsAPI{temporalClient: temporalClient, cantemoClient: cantemoClient},
		ExportAPI:        ExportAPI{temporalClient: temporalClient, vidispine: vidispineClient},
		CantemoAPI:       CantemoAPI{temporalClient: temporalClient},
		VaultAPI:         VaultAPI{vidispine: vidispineClient, rest: vidispineRest},
		EditorialAPI: *NewEditorialAPI(editorialDB, vidispineClient, cantemoClient, playoutClient,
			newMembersSearcher(), restVidispineMetadata{rest: vidispineRest}),
		LiveIngestAPI: LiveIngestAPI{temporalClient: temporalClient},
	}

	if os.Getenv("STATIC_FILE_PATH") != "" {
		staticFilePath = os.Getenv("STATIC_FILE_PATH")
	}

	path, handler := apiv1connect.NewAPIServiceHandler(api)

	handler = withCORS(handler)

	mux := http.NewServeMux()
	mux.Handle(path, handler)
	mux.Handle("/upload", uploadHandler{
		TemporalClient: temporalClient,
		TempPath:       tempPath,
	})

	// Media proxies (auth'd, server-side fetch — never expose upstream URLs).
	mux.Handle("/transcription/preview", transcriptionPreviewHandler{
		transcription: &api.TranscriptionAPI,
		cantemoToken:  cantemoToken,
	})

	mux.Handle("/editorial/preview", editorialPreviewHandler{
		editorial:    &api.EditorialAPI,
		cantemoToken: cantemoToken,
	})

	mux.Handle("/vault/thumbnail", newVaultThumbnailHandler(&api.VaultAPI))
	mux.Handle("/vault/preview", vaultPreviewHandler{
		cantemo:      cantemoClient,
		cantemoToken: cantemoToken,
	})
	mux.Handle("/vault/image", newVaultImageHandler(cantemoClient, cantemoToken))
	mux.Handle("/vault/waveform", newVaultWaveformHandler(&api.VaultAPI))

	mux.Handle("/subtitle-style-preview", subtitleStylePreviewHandler{})
	mux.Handle("/overlay-preview", overlayPreviewHandler{})

	mux.Handle("/", http.HandlerFunc(serveFiles))

	log.L.Debug().Msg("Starting server on http://localhost:8080/")

	err = http.ListenAndServe(":8080",
		h2c.NewHandler(mux, &http2.Server{}),
	)

	if err != nil {
		log.L.Error().Err(err).Msg("Error starting server")
	}
}

func serveFiles(w http.ResponseWriter, r *http.Request) {
	localPath := filepath.Join(staticFilePath, filepath.Clean(r.URL.Path))

	// SPA fallback: when the requested file doesn't exist (or is a directory),
	// serve index.html for client-side routes — paths without a file extension
	// such as /vault, /vault/, or /vault/123 — so they resolve instead of
	// 404ing. Real assets (.js/.css/images) are still served as-is and 404 when
	// genuinely missing.
	if info, err := os.Stat(localPath); err != nil || info.IsDir() {
		if filepath.Ext(localPath) == "" {
			localPath = filepath.Join(staticFilePath, "index.html")
		}
	}

	http.ServeFile(w, r, localPath)
}
