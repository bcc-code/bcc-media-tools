package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	exportworkflows "github.com/bcc-code/bcc-media-flows/workflows/export"
	"github.com/samber/lo"
	"google.golang.org/protobuf/proto"
)

type PermissionsAPI struct{}

func (_ PermissionsAPI) GetPermissions(_ context.Context, req *connect.Request[apiv1.Void]) (*connect.Response[apiv1.Permissions], error) {
	email := getEmail(req)
	if email == "" {
		return nil, connect.NewError(400, fmt.Errorf("missing email header"))
	}

	permissions := PermissionsForEmail(email)
	res := connect.NewResponse(permissions)
	return res, nil
}

func (_ PermissionsAPI) UpdatePermissions(_ context.Context, req *connect.Request[apiv1.SetPermissionsRequest]) (*connect.Response[apiv1.Void], error) {
	if !IsAdmin(req) {
		return nil, connect.NewError(403, fmt.Errorf("not authorized"))
	}

	permissions, err := readPermissionsFile()
	if err != nil {
		return nil, connect.NewError(500, err)
	}

	email := strings.ToLower(req.Msg.Email)
	permissions[email] = req.Msg.Permissions

	err = writePermissionsFile(permissions)
	if err != nil {
		return nil, connect.NewError(500, err)
	}

	return connect.NewResponse(&apiv1.Void{}), err
}

func (_ PermissionsAPI) DeletePermissions(_ context.Context, req *connect.Request[apiv1.DeletePermissionsRequest]) (*connect.Response[apiv1.Void], error) {
	if !IsAdmin(req) {
		return nil, connect.NewError(403, fmt.Errorf("not authorized"))
	}

	permissions, err := readPermissionsFile()
	if err != nil {
		return nil, connect.NewError(500, err)
	}

	delete(permissions, req.Msg.Email)

	err = writePermissionsFile(permissions)
	if err != nil {
		return nil, connect.NewError(500, err)
	}

	return connect.NewResponse(&apiv1.Void{}), err
}

func (_ PermissionsAPI) ListPermissions(_ context.Context, req *connect.Request[apiv1.Void]) (*connect.Response[apiv1.PermissionsList], error) {
	if !IsAdmin(req) {
		return nil, connect.NewError(http.StatusUnauthorized, fmt.Errorf("not authorized"))
	}

	permissions, err := readPermissionsFile()
	if err != nil {
		return nil, connect.NewError(500, err)
	}

	res := connect.NewResponse(&apiv1.PermissionsList{
		Permissions: permissions,
	})
	return res, nil
}

var PermissionsFile = path.Join(os.Getenv("CONFIG_ROOT"), "permissions.json")

func readPermissionsFile() (map[string]*apiv1.Permissions, error) {
	permissionsBytes, err := os.ReadFile(PermissionsFile)
	if err != nil {
		return nil, err
	}

	permissions := make(map[string]*apiv1.Permissions)
	err = json.Unmarshal(permissionsBytes, &permissions)
	if err != nil {
		return nil, err
	}

	for _, p := range permissions {
		replaceVODWithB2(p)
	}

	return permissions, nil
}

// replaceVODWithB2 turns permission for the old VOD export into permission for the B2
// export that replaced it, so nobody who could export to VOD loses it.
func replaceVODWithB2(p *apiv1.Permissions) {
	vod := exportworkflows.AssetExportDestinationVOD.Value
	if !slices.Contains(p.GetExport().GetDestinations(), vod) {
		return
	}
	p.Export.Destinations = lo.Uniq(lo.Map(p.Export.Destinations, func(d string, _ int) string {
		if d == vod {
			return exportworkflows.AssetExportDestinationB2.Value
		}
		return d
	}))
}

func writePermissionsFile(permissions map[string]*apiv1.Permissions) error {
	permissionsBytes, err := json.Marshal(permissions)
	if err != nil {
		return err
	}

	err = os.WriteFile(PermissionsFile, permissionsBytes, 0644)
	// Even after a failed write: the file may have changed in part.
	forgetCachedPermissions()
	if err != nil {
		return err
	}

	return nil
}

// permissionsCache keeps the parsed permissions file until it changes on
// disk (another modification time or size), so permission checks on every
// request don't read and parse it each time. A write from here forgets it
// at once: an edit of the same size within the file system's time
// resolution would otherwise go unseen. Keyed by path, as tests point
// PermissionsFile elsewhere.
var permissionsCache struct {
	sync.Mutex
	path    string
	modTime time.Time
	size    int64
	perms   map[string]*apiv1.Permissions
}

// cachedPermissions returns the permissions file as parsed, or nil when it
// can't be read. The map is shared: callers must not change it.
func cachedPermissions() map[string]*apiv1.Permissions {
	info, err := os.Stat(PermissionsFile)
	if err != nil {
		return nil
	}
	c := &permissionsCache
	c.Lock()
	defer c.Unlock()
	if c.perms != nil && c.path == PermissionsFile && c.modTime.Equal(info.ModTime()) && c.size == info.Size() {
		return c.perms
	}
	perms, err := readPermissionsFile()
	if err != nil {
		return nil
	}
	c.path, c.modTime, c.size, c.perms = PermissionsFile, info.ModTime(), info.Size(), perms
	return perms
}

// forgetCachedPermissions makes the next check read the file again. A check
// that read the file before a write and stores it after is forgotten too,
// as this waits for it.
func forgetCachedPermissions() {
	c := &permissionsCache
	c.Lock()
	c.perms = nil
	c.Unlock()
}

func PermissionsForEmail(email string) *apiv1.Permissions {
	email = strings.ToLower(email)
	if cached, ok := cachedPermissions()[email]; ok {
		// A copy: the cached entry is shared between requests.
		perms := proto.Clone(cached).(*apiv1.Permissions)
		// An entry written by hand may have no bmm block.
		if perms.Bmm == nil {
			perms.Bmm = &apiv1.BMMPermission{}
		}
		sort.Slice(perms.Bmm.Podcasts, func(i, j int) bool {
			return perms.Bmm.Podcasts[i] > perms.Bmm.Podcasts[j]
		})
		perms.Email = email
		return perms
	}

	return &apiv1.Permissions{
		Admin: false,
		Email: email,
		Bmm: &apiv1.BMMPermission{
			Albums:    make([]string, 0),
			Languages: make([]string, 0),
			Admin:     false,
		},
		Transcription: &apiv1.TranscriptionPermission{
			Admin:       false,
			Mediabanken: false,
		},
		Export: &apiv1.ExportPermission{
			Destinations: make([]string, 0),
			Admin:        false,
		},
		VbExport: &apiv1.VBExportPermission{
			Destinations: make([]string, 0),
			Admin:        false,
		},
		Cantemo:    &apiv1.CantemoPermission{},
		Vault:      &apiv1.VaultPermission{},
		Shorts:     &apiv1.ShortsPermission{},
		Editorial:  &apiv1.EditorialPermission{},
		LiveIngest: &apiv1.LiveIngestPermission{},
		RoughCut:   &apiv1.RoughCutPermission{},
	}
}

func IsAdmin[T any](req *connect.Request[T]) bool {
	email := getEmail(req)
	return PermissionsForEmail(email).Admin
}
