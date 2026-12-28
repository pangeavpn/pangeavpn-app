//go:build darwin

package platform

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The real lock on real pf. It cuts the machine off for some seconds.
func TestLivePFLockStaysInForce(t *testing.T) {
	if os.Getenv("PANGEA_LIVE_LOCK") != "1" {
		t.Skip("set PANGEA_LIVE_LOCK=1 on a disposable machine")
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	if !nobodyReaches() {
		t.Skipf("%s is not reachable from this machine", liveTarget)
	}
	t.Setenv("PANGEA_APP_SUPPORT_DIR", t.TempDir())
	conf, err := os.ReadFile(pfConfPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	ks := &darwinKillSwitch{}
	t.Cleanup(func() {
		_ = os.WriteFile(pfConfPath, conf, 0o644)
		_ = exec.Command("/sbin/pfctl", "-f", pfConfPath).Run()
	})
	t.Cleanup(func() { _ = ks.Clear(t.Context()) })
	blocked := func(when string) {
		t.Helper()
		if nobodyReaches() {
			t.Errorf("%s: %s is reachable beside the lock", when, liveTarget)
		}
	}

	if err := ks.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if err := verifyPFCallsAnchor(ctx); err != nil || !nobodyReaches() {
		t.Errorf("prepared: %v; %s must still be in reach", err, liveTarget)
	}

	if err := ks.Enable(ctx, []string{"192.0.2.1"}, false, false); err != nil {
		t.Fatal(err)
	}
	blocked("locked")
	if restored, err := ks.Reassert(ctx); restored || err != nil {
		t.Errorf("a live lock was put back: %v (%v)\n%s", restored, err, pfctl(t, "", "-s", "rules"))
	}

	// As macOS does for Internet Sharing and virtual machines: an anchor after ours that passes all.
	pfctl(t, string(conf)+"\n"+pfAnchorLine+"\nanchor \"pangea-late\"\n", "-f", "-")
	pfctl(t, "pass out all keep state\n", "-a", "pangea-late", "-f", "-")
	t.Cleanup(func() { _ = exec.Command("/sbin/pfctl", "-a", "pangea-late", "-F", "all").Run() })
	blocked("with a later anchor that passes all")

	// Another program loads rules of its own; ours stay in the kernel, uncalled.
	pfctl(t, "pass out all keep state\n", "-f", "-")
	if !strings.Contains(pfctl(t, "", "-a", pfAnchorName, "-s", "rules"), "quick all") {
		t.Error("our anchor was emptied too; the test would prove nothing")
	}
	open, err := net.DialTimeout("tcp", liveTarget+":80", 3*time.Second)
	if err != nil {
		t.Fatalf("with the lock uncalled %s is still out of reach: %v; the test would prove nothing", liveTarget, err)
	}
	defer open.Close()
	if ks.lockLive() {
		t.Error("a lock that pf no longer evaluates counts as live")
	}
	if restored, err := ks.Reassert(ctx); !restored || err != nil {
		t.Fatalf("the lock was not put back: %v (%v)", restored, err)
	}
	blocked("put back")
	_ = open.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = open.Write([]byte("GET / HTTP/1.0\r\n\r\n"))
	if n, _ := open.Read(make([]byte, 1)); n > 0 {
		t.Error("a connection opened without the lock still gets answers beside it")
	}

	// And one of ours whose reference to pf another program voided.
	_ = exec.Command("/sbin/pfctl", "-d").Run()
	_ = exec.Command("/sbin/pfctl", "-e").Run()
	if err := ks.Clear(ctx); err != nil {
		t.Errorf("Clear: %v", err)
	}
	if !nobodyReaches() {
		t.Error("cleared, yet nothing gets out")
	}
}

// A line in /etc/pf.conf that names a file that is gone fails all of it. The lock has to hold
// without it: when it goes on, after another program has emptied pf, and from the boot job.
func TestLivePFLockHoldsWithABrokenPFConf(t *testing.T) {
	requireLivePF(t)
	if !nobodyReaches() {
		t.Skipf("%s is not reachable from this machine", liveTarget)
	}
	t.Setenv("PANGEA_APP_SUPPORT_DIR", t.TempDir())
	conf, err := os.ReadFile(pfConfPath)
	if err != nil {
		t.Fatal(err)
	}
	ks := &darwinKillSwitch{}
	t.Cleanup(func() {
		_ = os.WriteFile(pfConfPath, conf, 0o644)
		_ = exec.Command("/sbin/pfctl", "-f", pfConfPath).Run()
	})
	t.Cleanup(func() {
		if err := ks.Clear(context.Background()); err != nil {
			t.Errorf("Clear: %v", err)
		}
	})
	if err := os.WriteFile(pfConfPath, append(conf, "anchor \"pangea-gone\"\nload anchor \"pangea-gone\" from \"/etc/pf.anchors/pangea-gone\"\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if exec.Command("/sbin/pfctl", "-n", "-f", pfConfPath).Run() == nil {
		t.Fatal("pf takes the broken file; the test would prove nothing")
	}
	blocked := func(when string) {
		t.Helper()
		if err := verifyPFAnchorLive(t.Context()); err != nil || !pfEnabled(t.Context()) || nobodyReaches() {
			t.Errorf("%s: the lock is not in force (%v)", when, err)
		}
	}
	empty := func() {
		t.Helper()
		_ = exec.Command("/sbin/pfctl", "-F", "all").Run()
		if !nobodyReaches() {
			t.Errorf("with pf empty %s is still out of reach; the test would prove nothing", liveTarget)
		}
	}

	empty()
	if err := ks.Enable(t.Context(), []string{"192.0.2.1"}, false, true); err != nil {
		t.Fatal(err)
	}
	blocked("locked")
	empty()
	if restored, err := ks.Reassert(t.Context()); !restored || err != nil {
		t.Errorf("the lock was not put back: %v (%v)", restored, err)
	}
	blocked("put back")

	// As after a restart: the file is all there is.
	boot := func(when string) {
		t.Helper()
		empty()
		_ = exec.Command("/sbin/pfctl", "-a", pfAnchorName, "-F", "all").Run()
		_ = exec.Command("/sbin/pfctl", "-d").Run()
		if out, err := exec.Command("/bin/sh", "-c", bootJob(t, pfAnchorFilePath)).CombinedOutput(); err != nil {
			t.Errorf("the boot job: %v\n%s", err, out)
		}
		blocked(when)
	}
	boot("booted")
	var stock []string
	for line := range strings.SplitSeq(string(conf), "\n") {
		if !strings.Contains(line, pfAnchorName) {
			stock = append(stock, line)
		}
	}
	if err := os.WriteFile(pfConfPath, []byte(strings.Join(stock, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	boot("booted after macOS put its own pf.conf back")
}
