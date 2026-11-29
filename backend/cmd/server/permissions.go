package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"

	"connectrpc.com/connect"
)

type PermissionsAPI struct{}

func (_ PermissionsAPI) GetPermissions(_ context.Context, req *connect.Request[apiv1.Void]) (*connect.Response[apiv1.Permissions], error) {
	perms, err := requirePerm(req, nil)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(perms), nil
}

func (_ PermissionsAPI) UpdatePermissions(_ context.Context, req *connect.Request[apiv1.SetPermissionsRequest]) (*connect.Response[apiv1.Void], error) {
	if _, err := requirePerm(req, (*apiv1.Permissions).GetAdmin); err != nil {
		return nil, err
	}

	permissions, err := readPermissionsFile()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	email := strings.ToLower(req.Msg.Email)
	permissions[email] = req.Msg.Permissions

	err = writePermissionsFile(permissions)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&apiv1.Void{}), err
}

func (_ PermissionsAPI) DeletePermissions(_ context.Context, req *connect.Request[apiv1.DeletePermissionsRequest]) (*connect.Response[apiv1.Void], error) {
	if _, err := requirePerm(req, (*apiv1.Permissions).GetAdmin); err != nil {
		return nil, err
	}

	permissions, err := readPermissionsFile()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	delete(permissions, strings.ToLower(req.Msg.Email))

	err = writePermissionsFile(permissions)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&apiv1.Void{}), err
}

func (_ PermissionsAPI) ListPermissions(_ context.Context, req *connect.Request[apiv1.Void]) (*connect.Response[apiv1.PermissionsList], error) {
	if _, err := requirePerm(req, (*apiv1.Permissions).GetAdmin); err != nil {
		return nil, err
	}

	permissions, err := readPermissionsFile()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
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

	return permissions, nil
}

func writePermissionsFile(permissions map[string]*apiv1.Permissions) error {
	permissionsBytes, err := json.Marshal(permissions)
	if err != nil {
		return err
	}

	return os.WriteFile(PermissionsFile, permissionsBytes, 0644)
}

// PermissionsForEmail is what the permissions file gives email; someone not
// in it gets none. Proto getters are nil-safe, so missing sections need no
// defaults.
func PermissionsForEmail(email string) *apiv1.Permissions {
	email = strings.ToLower(email)
	permissions, _ := readPermissionsFile()
	perms, ok := permissions[email]
	if !ok {
		return &apiv1.Permissions{Email: email}
	}
	slices.SortFunc(perms.GetBmm().GetPodcasts(), func(a, b string) int { return cmp.Compare(b, a) })
	perms.Email = email
	return perms
}
