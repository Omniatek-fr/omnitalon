//go:build windows

package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// systemNeedsRuntime reads the versions of the three libraries in the system folder. A 64-bit process reads the 64-bit
// System32. A version that cannot be read counts as needed.
func systemNeedsRuntime() bool {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return true
	}
	return runtimeNeeded(func(name string) (fileVersion, error) { return readFileVersion(filepath.Join(sys, name)) })
}

// readFileVersion reads the fixed file version of a binary: major and minor are the two halves of FileVersionMS.
func readFileVersion(path string) (fileVersion, error) {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil {
		return fileVersion{}, err
	}
	if size == 0 {
		return fileVersion{}, errors.New("pas de ressource de version")
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return fileVersion{}, err
	}
	var info *windows.VS_FIXEDFILEINFO
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&info), &n); err != nil {
		return fileVersion{}, err
	}
	if info == nil || n < uint32(unsafe.Sizeof(*info)) {
		return fileVersion{}, errors.New("version illisible")
	}
	return fileVersion{Major: int(info.FileVersionMS >> 16), Minor: int(info.FileVersionMS & 0xFFFF)}, nil
}

var (
	wintrust                      = windows.NewLazySystemDLL("wintrust.dll")
	procWTHelperProvDataFromState = wintrust.NewProc("WTHelperProvDataFromStateData")
	procWTHelperGetProvSigner     = wintrust.NewProc("WTHelperGetProvSignerFromChain")
	procWTHelperGetProvCert       = wintrust.NewProc("WTHelperGetProvCertFromChain")
)

// cryptProviderCert is the start of CRYPT_PROVIDER_CERT: the size, then the certificate.
type cryptProviderCert struct {
	size uint32
	cert *windows.CertContext
}

const oidOrganizationName = "2.5.4.10\x00"

// verifyMicrosoftSignature accepts a file whose embedded Authenticode signature is valid with a chain that Windows
// trusts, and whose signer certificate has the organisation "Microsoft Corporation". There is no window and no online
// revocation lookup.
func verifyMicrosoftSignature(path string) (err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	file := &windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: p}
	data := &windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(file),
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		ProvFlags:                       windows.WTD_REVOCATION_CHECK_NONE | windows.WTD_CACHE_ONLY_URL_RETRIEVAL,
	}
	// Windows keeps pointers to these between VERIFY and CLOSE: they must not move. Unpin runs after the CLOSE below.
	var pin runtime.Pinner
	pin.Pin(data)
	pin.Pin(file)
	pin.Pin(p)
	defer pin.Unpin()
	verr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
	// Every VERIFY is closed, refused or not: the file stays locked otherwise.
	defer func() {
		data.StateAction = windows.WTD_STATEACTION_CLOSE
		if cerr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data); err == nil && cerr != nil {
			err = cerr
		}
	}()
	if verr != nil {
		return fmt.Errorf("signature Authenticode invalide : %w", verr)
	}
	org, err := signerOrganization(data.StateData)
	if err != nil {
		return err
	}
	if org != "Microsoft Corporation" {
		return fmt.Errorf("le signataire est %q, pas « Microsoft Corporation »", org)
	}
	return nil
}

// signerOrganization reads the organisation of the first signer's certificate from the verified state.
func signerOrganization(state windows.Handle) (string, error) {
	prov, _, _ := procWTHelperProvDataFromState.Call(uintptr(state))
	if prov == 0 {
		return "", errors.New("unreadable signer: no data from the check")
	}
	sgnr, _, _ := procWTHelperGetProvSigner.Call(prov, 0, 0, 0) // first signature, not a counter-signature
	if sgnr == 0 {
		return "", errors.New("signataire illisible : pas de signataire")
	}
	pc, _, _ := procWTHelperGetProvCert.Call(sgnr, 0) // index 0 is the signing certificate
	if pc == 0 {
		return "", errors.New("signataire illisible : pas de certificat")
	}
	// pc points into memory that Windows owns until the state is closed.
	cert := (*cryptProviderCert)(*(*unsafe.Pointer)(unsafe.Pointer(&pc))).cert
	if cert == nil {
		return "", errors.New("signataire illisible : certificat absent")
	}
	oid := []byte(oidOrganizationName)
	n := windows.CertGetNameString(cert, windows.CERT_NAME_ATTR_TYPE, 0, unsafe.Pointer(&oid[0]), nil, 0)
	if n <= 1 {
		return "", errors.New("signataire illisible : pas d'organisation dans le certificat")
	}
	buf := make([]uint16, n)
	windows.CertGetNameString(cert, windows.CERT_NAME_ATTR_TYPE, 0, unsafe.Pointer(&oid[0]), &buf[0], n)
	return windows.UTF16ToString(buf), nil
}
