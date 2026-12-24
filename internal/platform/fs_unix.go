//go:build !windows

package platform

import (
	"fmt"
	"io/fs"
	"os"

	"github.com/3shu/client-ai/internal/i18n"
)

const foldEnvCase = false

func isExecutable(_ string, info os.FileInfo) bool {
	return info.Mode().Perm()&0o111 != 0
}

// restrict does nothing: Mkdir already applied 0700, and the umask can
// only remove bits.
func restrict(string) error { return nil }

func openTo(_ string, e fs.DirEntry) (string, bool, error) {
	info, err := e.Info()
	if err != nil {
		return "", false, err
	}
	perm := info.Mode().Perm()
	return fmt.Sprintf("%o", perm), perm&0o077 != 0, nil
}

func privateHint(root string) string {
	return fmt.Sprintf(i18n.T("Restrict the access: chmod -R go-rwx %s (folders %o, files %o).",
		"Restringe el acceso: chmod -R go-rwx %s (carpetas %o, archivos %o)."), root, SecureDirPerm, SecureFilePerm)
}
