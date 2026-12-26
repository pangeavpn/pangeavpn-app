package diag

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/hostSnapshot.ts. As in the TS there are collectors for
// Windows and macOS only; the app collects nothing on Linux.

const (
	hostSnapshotTimeout  = 20 * time.Second
	hostSnapshotMaxBytes = 256 * 1024
)

const softwarePattern = "vpn|nord|mullvad|proton|express|surfshark|cyberghost|windscribe|tunnelbear|privateinternet|zscaler|umbrella|" +
	"cloudflare|warp|adguard|nextdns|eset|kaspersky|norton|mcafee|bitdefender|avast|avg|malwarebytes|sophos|" +
	"crowdstrike|sentinel|webroot|trend|wireguard|openvpn|wintun|pangea|killer|rivet"

// What the daemon cannot see from inside the tunnel: the security and VPN
// software beside it, the adapters it competes with, and the firewall's stance.
var windowsScript = strings.Join([]string{
	"$ErrorActionPreference = 'SilentlyContinue'",
	"'## system'",
	"$os = Get-CimInstance Win32_OperatingSystem; 'system | ' + $os.Caption + ' | build=' + $os.BuildNumber + ' | boot=' + $os.LastBootUpTime.ToUniversalTime().ToString('o') + ' | uptimeMin=' + [int]((Get-Date) - $os.LastBootUpTime).TotalMinutes",
	"Get-TimeZone | ForEach-Object { 'timezone | ' + $_.Id + ' | utcOffsetMin=' + [int]$_.BaseUtcOffset.TotalMinutes }",
	// The service's own restarts (a crash, an upgrade install) are the one event
	// an otherwise healthy report cannot show from inside the app.
	"'## daemon service events'",
	"Get-WinEvent -FilterHashtable @{LogName='System'; ProviderName='Service Control Manager'; StartTime=(Get-Date).AddDays(-14)} | Where-Object { $_.Message -match 'Pangea' } | Select-Object -First 8 | ForEach-Object { 'svc | ' + $_.TimeCreated.ToUniversalTime().ToString('o') + ' | ' + $_.Id + ' | ' + (($_.Message -split \"`r?`n\")[0]) }",
	"'## security products'",
	"Get-CimInstance -Namespace root/SecurityCenter2 -ClassName AntiVirusProduct | ForEach-Object { 'av | ' + $_.displayName + ' | state=' + $_.productState }",
	"Get-CimInstance -Namespace root/SecurityCenter2 -ClassName FirewallProduct | ForEach-Object { 'fw | ' + $_.displayName + ' | state=' + $_.productState }",
	"'## services'",
	"Get-Service | Where-Object { $_.Name -match '" + softwarePattern + "' -or $_.DisplayName -match '" + softwarePattern + "' } | ForEach-Object { [string]$_.Status + ' | ' + $_.Name + ' | ' + $_.DisplayName }",
	"'## adapters'",
	"Get-NetAdapter -IncludeHidden | Where-Object { $_.InterfaceDescription -match 'wintun|wireguard|tap|tun|vpn|pangea' -or $_.Name -match 'pangea|vpn' } | ForEach-Object { [string]$_.Status + ' | ifIndex=' + $_.ifIndex + ' | ' + $_.Name + ' | ' + $_.InterfaceDescription }",
	"'## firewall profiles'",
	"Get-NetFirewallProfile | ForEach-Object { $_.Name + ' | enabled=' + $_.Enabled + ' | in=' + $_.DefaultInboundAction + ' | out=' + $_.DefaultOutboundAction }",
}, "\n")

// encodedCommand is PowerShell's -EncodedCommand form: UTF-16LE, base64.
func encodedCommand(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, 2*len(units))
	for i, u := range units {
		raw[2*i], raw[2*i+1] = byte(u), byte(u>>8)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// CollectWindowsHostSnapshot runs unelevated: everything it reads is open
// to a standard user.
func CollectWindowsHostSnapshot(ctx context.Context) (string, error) {
	return runSnapshot(ctx, "powershell.exe",
		[]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodedCommand(windowsScript)},
		true)
}

// DarwinSoftwarePattern is the macOS equivalent: the VPN/security/TLS-
// interception software the daemon cannot see from inside the tunnel. No bare
// "tun"/"tap" here — ifconfig lists adapters already, and those words make
// the process match too broad.
const DarwinSoftwarePattern = "vpn|nord|mullvad|proton|express|surfshark|cyberghost|windscribe|tunnelbear|privateinternet|" +
	"zscaler|netskope|umbrella|anyconnect|globalprotect|forcepoint|bluecoat|broadcom|symantec|" +
	"forti|paloalto|checkpoint|sophos|crowdstrike|sentinel|cylance|carbonblack|cloudflare|warp|" +
	"adguard|nextdns|eset|kaspersky|norton|mcafee|bitdefender|avast|malwarebytes|webroot|trend|" +
	"jamf|intune|santa|littlesnitch|lulu|murus|wireguard|openvpn|pangea"

// Each line labels its probe so a report reader can scan sections. The default
// route's interface + address, the resolver, any system proxy/PAC, and a
// filtered pass over processes and the system-trust CAs together show whether a
// filter or TLS interceptor (e.g. Zscaler) sits in front of this Mac. The
// diagnostics redactor keeps link-local and most RFC1918 addresses, so the LAN's
// shape survives while real endpoints are stripped. Hardware addresses, the
// gateway column, DNS search domains and proxy host names are never read out:
// each can place or name the sender.
var darwinScript = strings.Join([]string{
	"echo '## os'; sw_vers 2>/dev/null",
	"echo '## interfaces'; ifconfig 2>/dev/null | grep -Ewv 'ether|lladdr'",
	"echo '## default route'; route -n get default 2>/dev/null",
	// Destination, flags and interface. netstat shortens a network to "203.0.113",
	// so the prefix length is written back for the redactor to recognise it.
	"echo '## routing table (inet)'; netstat -rn -f inet 2>/dev/null | head -n 40 | " +
		"awk 'NF >= 4 { if ($1 ~ /^[0-9]+([.][0-9]+)?([.][0-9]+)?$/) $1 = $1 \"/\" 8 * split($1, o, \".\"); print $1, $3, $4 }'",
	"echo '## dns'; scutil --dns 2>/dev/null | grep -Ei 'nameserver|if_index|reach' | head -n 40; " +
		"echo \"search domains: $(scutil --dns 2>/dev/null | grep -c 'search domain')\"",
	// Does outbound UDP work at all, and does QUIC on 443 specifically? A filter
	// that blocks UDP/443 (common with Zscaler) stops hysteria2/tuic while leaving
	// DNS/UDP53 alone, so the two lines together localise the block.
	"echo '## udp egress'; " +
		"if command -v dig >/dev/null 2>&1; then " +
		"if [ -n \"$(dig +time=2 +tries=1 +short @1.1.1.1 cloudflare.com A 2>/dev/null)\" ]; then echo 'udp/53 to 1.1.1.1: ok'; else echo 'udp/53 to 1.1.1.1: no reply (blocked or filtered)'; fi; " +
		"else echo 'udp/53: dig unavailable'; fi; " +
		"if curl --http3-only -s -o /dev/null -m 4 https://cloudflare.com 2>/dev/null; then echo 'quic udp/443 to cloudflare: ok'; " +
		"else echo 'quic udp/443 to cloudflare: failed (blocked, or this curl lacks http3)'; fi",
	"echo '## system proxies'; scutil --proxy 2>/dev/null | grep -E '(Enable|Port|ExcludeSimpleHostnames) :'",
	"echo '## network services'; networksetup -listnetworkserviceorder 2>/dev/null",
	"echo '## interceptor/security software (processes)'; ps -axo comm= 2>/dev/null | grep -Ei '" + DarwinSoftwarePattern + "' | sort -u | head -n 60",
	"echo '## system-trust CAs matching known interceptors'; security find-certificate -a /Library/Keychains/System.keychain 2>/dev/null | grep -i labl | grep -Ei '" + DarwinSoftwarePattern + "' | sort -u | head -n 40",
}, "\n")

// CollectDarwinHostSnapshot runs unelevated: it reads only what a standard
// user may, and never a private key (find-certificate on the System keychain
// lists cert labels, not secrets). probes are the TLS SNI probes
// (collectSniProbe per target in the TS), run alongside; as with
// Promise.all, the first to fail fails the whole snapshot.
func CollectDarwinHostSnapshot(ctx context.Context, probes []func(context.Context) (string, error)) (string, error) {
	tasks := append([]func(context.Context) (string, error){
		func(ctx context.Context) (string, error) {
			return runSnapshot(ctx, "/bin/sh", []string{"-c", darwinScript}, false)
		},
	}, probes...)
	results := make([]string, len(tasks))
	errs := make(chan error, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := task(ctx)
			results[i] = out
			errs <- err
		}()
	}
	for range tasks {
		if err := <-errs; err != nil {
			return "", err
		}
	}
	wg.Wait()
	var parts []string
	for _, r := range results {
		if r != "" {
			parts = append(parts, r)
		}
	}
	return strings.Join(parts, "\n"), nil
}

// MaxBufferError is the RangeError execFile reports when a stream overflows
// maxBuffer (ERR_CHILD_PROCESS_STDIO_MAXBUFFER).
type MaxBufferError struct{ Stream string }

func (e *MaxBufferError) Error() string { return e.Stream + " maxBuffer length exceeded" }

// cappedBuffer keeps up to limit bytes and calls over once when more arrive.
type cappedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
	over  func()
	hit   bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.limit - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:max(room, 0)])
		if !c.hit {
			c.hit = true
			c.over()
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *cappedBuffer) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Bytes()
}

// runSnapshot is the TS's execFile call and callback: run with a timeout
// and an output cap, killing the child (SIGTERM) on either; trust stdout,
// and only fail when nothing came — a trailing grep with no match exits
// non-zero though the sections above it printed.
func runSnapshot(ctx context.Context, file string, args []string, hide bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, hostSnapshotTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, args...)
	hideWindow(cmd, hide)
	cmd.Cancel = func() error { return terminate(cmd) }
	cmd.WaitDelay = 2 * time.Second
	var overMu sync.Mutex
	var overflowed *MaxBufferError
	overflow := func(stream string) func() {
		return func() {
			overMu.Lock()
			defer overMu.Unlock()
			if overflowed == nil {
				overflowed = &MaxBufferError{Stream: stream}
				_ = terminate(cmd)
			}
		}
	}
	stdout := &cappedBuffer{limit: hostSnapshotMaxBytes, over: overflow("stdout")}
	stderr := &cappedBuffer{limit: hostSnapshotMaxBytes, over: overflow("stderr")}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	runErr := cmd.Run()
	errOut := clientkit.JSDecodeUTF8(stderr.bytes())
	var err error
	switch {
	case runErr != nil && errors.Is(runErr, exec.ErrNotFound), runErr != nil && cmd.Process == nil:
		err = fmt.Errorf("spawn %s ENOENT", file)
	case overflowed != nil:
		err = overflowed
	case runErr != nil:
		err = fmt.Errorf("Command failed: %s\n%s", strings.Join(append([]string{file}, args...), " "), errOut)
	}
	text := clientkit.JSTrim(clientkit.JSDecodeUTF8(stdout.bytes()))
	if err != nil && text == "" {
		return "", err
	}
	if text != "" {
		return text, nil
	}
	if detail := clientkit.JSTrim(errOut); detail != "" {
		return "<empty>\n" + detail, nil
	}
	return "<empty>", nil
}
