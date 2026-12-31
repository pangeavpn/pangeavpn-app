//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
)

const dnsmasqFile = "/tmp/dnsmasq.d/pangea-router.conf"

func run(stdin, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// online says whether there is a way out at all.
func online() bool {
	routes, err := run("", "ip", "-4", "route", "show", "default")
	return err == nil && strings.TrimSpace(routes) != ""
}

// become puts a program in this one's place, so that procd goes on watching the right process.
func become(args []string) error { return syscall.Exec(args[0], args, os.Environ()) }

func hasPref(listing, pref, bridge string) bool {
	return slices.ContainsFunc(strings.Split(listing, "\n"), func(line string) bool {
		return strings.HasPrefix(line, pref+":") && slices.Contains(strings.Fields(line), bridge)
	})
}

// applyGuard adds the ip rules that are missing. The refusing ones go in first.
func applyGuard() error {
	v4, v6 := guardRules()
	var errs []error
	for _, f := range []struct {
		family string
		rules  [][]string
	}{{"-4", v4}, {"-6", v6}} {
		listing, err := run("", "ip", f.family, "rule")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, rule := range slices.Backward(f.rules) {
			if hasPref(listing, rule[1], rule[3]) {
				continue
			}
			if _, err := run("", "ip", append([]string{f.family, "rule", "add"}, rule...)...); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// tunnelInterface is the device the default half of the daemon's table leads to, "" without one.
func tunnelInterface() string {
	table, err := run("", "ip", "-4", "route", "show", "table", tunnelTable)
	if err != nil {
		return ""
	}
	return tunnelOf(table)
}

// applyFirewall makes our chains what the plan says. They are rewritten only when they differ, as a
// firewall reload empties the tables behind our back.
func applyFirewall(tun string, last map[string]string) error {
	var errs []error
	for _, c := range firewallPlan(tun) {
		listing, _ := run("", "iptables", "-w", "5", "-t", c.table, "-S", c.chain)
		hook, err := run("", "iptables", "-w", "5", "-t", c.table, "-S", c.hook)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		hooked := strings.Contains(hook, "-j "+c.chain+"\n")
		key := c.table + c.chain
		if hooked && listing != "" && last[key] == tun+"\n"+listing {
			continue
		}
		if _, err := run(restoreScript(c, hooked), "iptables-restore", "-w", "5", "--noflush"); err != nil {
			errs = append(errs, err)
			continue
		}
		listing, _ = run("", "iptables", "-w", "5", "-t", c.table, "-S", c.chain)
		last[key] = tun + "\n" + listing
	}
	return errors.Join(errs...)
}

// applyDNS points dnsmasq at the resolvers; none gives it back its own.
func applyDNS(servers []string) error {
	want := dnsmasqConf(servers)
	have, _ := os.ReadFile(dnsmasqFile)
	if string(have) == want {
		return nil
	}
	if want == "" {
		if err := os.Remove(dnsmasqFile); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		if err := os.MkdirAll("/tmp/dnsmasq.d", 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dnsmasqFile, []byte(want), 0o644); err != nil {
			return err
		}
	}
	_, err := run("", "/etc/init.d/dnsmasq", "restart")
	return err
}

// forgetConnections ends what the LAN had open before the tunnel, which would keep its old way out.
func forgetConnections() error {
	return os.WriteFile("/proc/net/nf_conntrack", []byte("f\n"), 0)
}

func removeNetwork() {
	_ = applyDNS(nil)
	for _, c := range firewallPlan("") {
		_, _ = run("", "iptables", "-w", "5", "-t", c.table, "-D", c.hook, "-j", c.chain)
		_, _ = run("", "iptables", "-w", "5", "-t", c.table, "-F", c.chain)
		_, _ = run("", "iptables", "-w", "5", "-t", c.table, "-X", c.chain)
	}
	v4, v6 := guardRules()
	for _, rule := range v4 {
		_, _ = run("", "ip", append([]string{"-4", "rule", "del"}, rule...)...)
	}
	for _, rule := range v6 {
		_, _ = run("", "ip", append([]string{"-6", "rule", "del"}, rule...)...)
	}
}
