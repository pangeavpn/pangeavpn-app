// Command pangea-router is PangeaVPN without a screen, for OpenWrt routers. "run" is the service: the
// desktop core with a shell that has no window, which keeps the VPN up and the LAN behind it. The other
// commands talk to it over a unix socket. The daemon runs beside it, as on a desktop.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

const (
	defaultStateDir = "/etc/pangeavpn"
	socketPath      = "/var/run/pangea-router.sock"
)

const usage = `usage: pangea-router <command>

  login             sign in with an account number (read from the terminal)
  login --browser   sign in with a browser on any device
  login --code      enter the code of a browser sign-in begun before
  login --retry     finish a browser sign-in that found the account's devices full
  devices           list the account's devices
  remove-device <id>  sign a device out, which frees its place
  servers           list the servers
  connect [id]      connect, and stay connected across restarts. Only the server named is used;
                    "connect auto" goes back to the least busy one. While connected it moves to the
                    other server, and the LAN waits until it is there
  transport <name>  auto, or the one transport to use, such as tectonic; from the next connect on
  dns <servers>     the resolvers to use through the tunnel: addresses, "adguard", or "default" for
                    the VPN's own; from the next connect on
  gaming on|off     send game traffic over two Tectonic lanes; from the next connect on
  disconnect        disconnect; the LAN then uses the internet without the VPN
  status            show the connection
  logout            sign out and free this router's device slot

  run               the service itself
  guard             put the rules in place that hold the LAN back until the VPN is up
  unguard           take them away
  await-clock <program>  wait until the clock is set, if the VPN is wanted, then become the program
`

// request is one command to the service, answer one line of its reply. A command may answer with
// several texts before the last line, which has Done set.
type request struct {
	Command string `json:"command"`
	Arg     string `json:"arg,omitempty"`
}

type answer struct {
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
	Done  bool   `json:"done,omitempty"`
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := dispatch(args); err != nil {
		fmt.Fprintln(os.Stderr, "pangea-router:", err)
		os.Exit(1)
	}
}

func dispatch(args []string) error {
	arg := ""
	if len(args) > 1 {
		arg = args[1]
	}
	switch args[0] {
	case "run":
		return runService(stateDir())
	case "guard":
		if !loadWanted(stateDir()).On {
			return nil
		}
		return applyGuard()
	case "unguard":
		removeNetwork()
		return nil
	case "await-clock":
		if arg == "" {
			return errors.New("which program?")
		}
		dir := stateDir()
		awaitClock(systemClock{}, func() bool { return loadWanted(dir).On }, online, time.Sleep)
		return become(args[1:])
	case "login":
		if arg == "--retry" {
			return ask(request{Command: "browser-retry"})
		}
		if arg == "--browser" || arg == "--code" {
			if arg == "--browser" {
				if err := ask(request{Command: "browser-start"}); err != nil {
					return err
				}
			}
			code, err := prompt("Code from the browser: ")
			if err != nil {
				return err
			}
			return ask(request{Command: "browser-code", Arg: code})
		}
		// Not taken from the command line, which every process can read.
		number, err := prompt("Account number: ")
		if err != nil {
			return err
		}
		return ask(request{Command: "login", Arg: number})
	case "servers", "connect", "disconnect", "status", "logout", "transport", "gaming", "devices", "remove-device", "dns":
		return ask(request{Command: args[0], Arg: strings.Join(args[1:], " ")})
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], usage)
}

func stateDir() string {
	if dir := strings.TrimSpace(os.Getenv("PANGEA_APP_SUPPORT_DIR")); dir != "" {
		return dir
	}
	return defaultStateDir
}

func prompt(text string) (string, error) {
	fmt.Fprint(os.Stderr, text)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return "", errors.New("nothing entered")
	}
	return line, nil
}

// ask sends one command to the service and prints what it answers.
func ask(req request) error {
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		return fmt.Errorf("the service is not running (/etc/init.d/pangeavpn start): %w", err)
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	dec := json.NewDecoder(conn)
	for {
		var a answer
		if err := dec.Decode(&a); err != nil {
			return fmt.Errorf("the service stopped answering: %w", err)
		}
		if a.Text != "" {
			fmt.Println(a.Text)
		}
		if a.Error != "" {
			return errors.New(a.Error)
		}
		if a.Done {
			return nil
		}
	}
}
