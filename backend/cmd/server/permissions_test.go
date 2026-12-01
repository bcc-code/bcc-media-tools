package main

import (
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
