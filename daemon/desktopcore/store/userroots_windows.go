//go:build windows

package store

import (
	"encoding/pem"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// readOSRoots: "bundled" is LocalMachine\Root, which the SYSTEM daemon
// already trusts; "system" is CurrentUser\Root, which Windows shows with the
// machine's roots inherited, plus the ones only this user added (a school or
// employer's inspecting proxy, typically).
func readOSRoots(store string) ([]string, error) {
	switch store {
	case "bundled":
		return windowsRootStore(windows.CERT_SYSTEM_STORE_LOCAL_MACHINE)
	case "system":
		return windowsRootStore(windows.CERT_SYSTEM_STORE_CURRENT_USER)
	}
	return nil, fmt.Errorf("unknown certificate store %q", store)
}

func windowsRootStore(location uint32) ([]string, error) {
	name, err := windows.UTF16PtrFromString("ROOT")
	if err != nil {
		return nil, err
	}
	h, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0,
		location|windows.CERT_STORE_READONLY_FLAG|windows.CERT_STORE_OPEN_EXISTING_FLAG,
		uintptr(unsafe.Pointer(name)))
	runtime.KeepAlive(name) // the call takes a bare address, which does not hold on to name
	if err != nil {
		return nil, err
	}
	defer windows.CertCloseStore(h, 0)

	var pems []string
	var cert *windows.CertContext
	for {
		cert, err = windows.CertEnumCertificatesInStore(h, cert)
		if err != nil {
			if errors.Is(err, windows.Errno(windows.CRYPT_E_NOT_FOUND)) {
				return pems, nil
			}
			return nil, err
		}
		der := unsafe.Slice(cert.EncodedCert, cert.Length)
		pems = append(pems, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	}
}
