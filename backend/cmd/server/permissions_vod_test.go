package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOldVODPermissionAllowsB2(t *testing.T) {
	old := PermissionsFile
	t.Cleanup(func() { PermissionsFile = old; forgetCachedPermissions() })
	PermissionsFile = filepath.Join(t.TempDir(), "permissions.json")
	require.NoError(t, os.WriteFile(PermissionsFile, []byte(`{
		"vod@x.no": {"export": {"destinations": ["vod", "bmm"]}},
		"both@x.no": {"export": {"destinations": ["vod", "b2"]}},
		"bmm@x.no": {"export": {"destinations": ["bmm"]}},
		"admin@x.no": {"export": {"admin": true}},
		"none@x.no": {}
	}`), 0o600))

	require.Equal(t, []string{"b2", "bmm"}, allowedDestinations(PermissionsForEmail("vod@x.no")))
	require.Equal(t, []string{"b2"}, PermissionsForEmail("both@x.no").Export.Destinations)
	require.Equal(t, []string{"bmm"}, allowedDestinations(PermissionsForEmail("bmm@x.no")))
	require.Equal(t, []string{"b2", "bmm", "bmm-integration", "isilon"}, allowedDestinations(PermissionsForEmail("admin@x.no")))
	require.Empty(t, allowedDestinations(PermissionsForEmail("none@x.no")))
	require.NotContains(t, vxUIDestinations(), "vod")
}
