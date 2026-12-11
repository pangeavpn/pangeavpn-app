// Command pangeacore-conformance lets the Electron app's unchanged tests run
// against the Go port (daemon/desktopcore, daemon/internal/clientkit). It
// reads one JSON request per line on stdin and writes one JSON reply per line
// on stdout, handling requests concurrently, and exits when stdin closes.
// See apps/desktop/conformance and docs/native-desktop.md.
//
// Each ported module registers itself in its own m_<dir>_<module>.go.
package main

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"os"
	"sync"
)

func main() {
	// Logs go to stderr, which the adapter forwards; stdout is the protocol.
	log.SetOutput(os.Stderr)
	session := newSession()
	out := json.NewEncoder(os.Stdout)
	var writeMu sync.Mutex
	var wg sync.WaitGroup

	in := bufio.NewReaderSize(os.Stdin, 1<<20)
	for {
		line, err := in.ReadBytes('\n')
		if len(line) > 0 {
			var req Request
			if jsonErr := json.Unmarshal(line, &req); jsonErr != nil {
				log.Printf("bad request line: %v", jsonErr)
			} else {
				wg.Add(1)
				// Admitted here, in the order read: see Session.Admit.
				run := session.Admit(req)
				go func() {
					defer wg.Done()
					reply := run()
					writeMu.Lock()
					defer writeMu.Unlock()
					if err := out.Encode(reply); err != nil {
						log.Printf("write reply: %v", err)
					}
				}()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatalf("read: %v", err)
		}
	}
	wg.Wait()
}
