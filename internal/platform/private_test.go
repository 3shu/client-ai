package platform

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

func TestPrivate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := MkdirPrivate(root); err != nil {
		t.Fatalf("MkdirPrivate: %v", err)
	}
	sub := filepath.Join(root, "sub")
	if err := MkdirPrivate(sub); err != nil {
		t.Fatalf("MkdirPrivate(sub): %v", err)
	}
	file := filepath.Join(sub, "config.yaml")
	if err := os.WriteFile(file, []byte("x"), SecureFilePerm); err != nil {
		t.Fatal(err)
	}

	found, err := CheckPrivate(root)
	if err != nil {
		t.Fatalf("CheckPrivate: %v", err)
	}
	if len(found) != 0 {
		t.Fatalf("CheckPrivate on new private tree = %v, want nothing", found)
	}

	testenv.MakePublic(t, file)
	found, err = CheckPrivate(root)
	if err != nil {
		t.Fatalf("CheckPrivate: %v", err)
	}
	if len(found) != 1 || found[0].Path != file || found[0].Detail == "" {
		t.Fatalf("CheckPrivate after MakePublic = %v, want only %s with a detail", found, file)
	}
}

func TestMkdirPrivateExisting(t *testing.T) {
	if err := MkdirPrivate(t.TempDir()); !os.IsExist(err) {
		t.Errorf("MkdirPrivate on an existing directory = %v, want an exists error", err)
	}
}
