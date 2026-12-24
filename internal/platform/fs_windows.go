//go:build windows

package platform

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/3shu/client-ai/internal/i18n"
)

const foldEnvCase = true

// defaultPathExt is what cmd.exe uses when PATHEXT is not set.
const defaultPathExt = ".COM;.EXE;.BAT;.CMD"

func isExecutable(path string, _ os.FileInfo) bool {
	ext := filepath.Ext(path)
	if ext == "" {
		return false
	}
	list := os.Getenv("PATHEXT")
	if list == "" {
		list = defaultPathExt
	}
	for _, e := range strings.Split(list, ";") {
		if e = strings.TrimSpace(e); e != "" && strings.EqualFold(e, ext) {
			return true
		}
	}
	return false
}

// trustedSIDs returns the accounts allowed in a private directory: the
// current user, SYSTEM and the Administrators group.
func trustedSIDs() ([]*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf(i18n.T("current user: %w", "no se pudo obtener el usuario actual: %w"), err)
	}
	sids := []*windows.SID{user.User.Sid}
	for _, t := range []windows.WELL_KNOWN_SID_TYPE{windows.WinLocalSystemSid, windows.WinBuiltinAdministratorsSid} {
		s, err := windows.CreateWellKnownSid(t)
		if err != nil {
			return nil, err
		}
		sids = append(sids, s)
	}
	return sids, nil
}

// restrict replaces the ACL of dir with a protected one that grants full
// control to the trusted accounts and is inherited by everything inside.
func restrict(dir string) error {
	sids, err := trustedSIDs()
	if err != nil {
		return err
	}
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(sids))
	for _, s := range sids {
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_UNKNOWN,
				TrusteeValue: windows.TrusteeValueFromSID(s),
			},
		})
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// openTo reports the first account outside the trusted ones that an
// allow entry of p's ACL grants access to.
func openTo(p string, _ fs.DirEntry) (string, bool, error) {
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", false, err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return "", false, err
	}
	if dacl == nil {
		return i18n.T("all users (no ACL)", "todos los usuarios (sin ACL)"), true, nil
	}
	trusted, err := trustedSIDs()
	if err != nil {
		return "", false, err
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return "", false, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		ok := false
		for _, t := range trusted {
			if sid.Equals(t) {
				ok = true
				break
			}
		}
		if !ok {
			return i18n.T("access for ", "acceso para ") + accountName(sid), true, nil
		}
	}
	return "", false, nil
}

func accountName(sid *windows.SID) string {
	if account, domain, _, err := sid.LookupAccount(""); err == nil {
		if domain != "" {
			return domain + `\` + account
		}
		return account
	}
	return sid.String()
}

func privateHint(root string) string {
	return fmt.Sprintf(i18n.T(`Restrict the access to your user, SYSTEM and Administrators: icacls "%s" /inheritance:r /grant:r "%%USERNAME%%:(OI)(CI)F" "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" and then icacls "%s\*" /reset /T`,
		`Restringe el acceso a tu usuario, SYSTEM y Administradores: icacls "%s" /inheritance:r /grant:r "%%USERNAME%%:(OI)(CI)F" "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" y después icacls "%s\*" /reset /T`), root, root)
}
