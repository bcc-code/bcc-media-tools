package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTestPermissions(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), 0644))
}

func TestPermissionsForEmail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permissions.json")
	old := PermissionsFile
	PermissionsFile = path
	t.Cleanup(func() { PermissionsFile = old })

	// An entry written by hand without a bmm block doesn't crash.
	writeTestPermissions(t, path, `{"kari@bcc.no":{"admin":true}}`)
	perms := PermissionsForEmail("Kari@bcc.no")
	assert.True(t, perms.GetAdmin())
	require.NotNil(t, perms.Bmm)
	assert.Equal(t, "kari@bcc.no", perms.Email)

	// Callers get a copy: changing it doesn't change what others get.
	perms.Admin = false
	assert.True(t, PermissionsForEmail("kari@bcc.no").GetAdmin())

	// A change to the file is seen (the cache follows its modification
	// time and size).
	writeTestPermissions(t, path, `{"kari@bcc.no":{"bmm":{},"admin":false}}`)
	future := time.Now().Add(time.Second)
	require.NoError(t, os.Chtimes(path, future, future))
	assert.False(t, PermissionsForEmail("kari@bcc.no").GetAdmin())

	// Someone not in the file, or no file at all: no permissions.
	assert.False(t, PermissionsForEmail("ola@bcc.no").GetAdmin())
	PermissionsFile = filepath.Join(t.TempDir(), "missing.json")
	assert.False(t, PermissionsForEmail("kari@bcc.no").GetAdmin())
}

// A write from here is seen at once, even when the file keeps its size and
// modification time (a file system with coarse timestamps).
func TestPermissionsWriteForgetsCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permissions.json")
	old := PermissionsFile
	PermissionsFile = path
	t.Cleanup(func() { PermissionsFile = old })

	// Admin moves from one person to the other: the same number of bytes.
	require.NoError(t, writePermissionsFile(map[string]*apiv1.Permissions{
		"kari@bcc.no": {Admin: true},
		"ola@bcc.no":  {},
	}))
	before, err := os.Stat(path)
	require.NoError(t, err)
	assert.True(t, PermissionsForEmail("kari@bcc.no").GetAdmin())

	require.NoError(t, writePermissionsFile(map[string]*apiv1.Permissions{
		"kari@bcc.no": {},
		"ola@bcc.no":  {Admin: true},
	}))
	require.NoError(t, os.Chtimes(path, before.ModTime(), before.ModTime()))
	after, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, before.Size(), after.Size())

	assert.False(t, PermissionsForEmail("kari@bcc.no").GetAdmin())
	assert.True(t, PermissionsForEmail("ola@bcc.no").GetAdmin())
}
