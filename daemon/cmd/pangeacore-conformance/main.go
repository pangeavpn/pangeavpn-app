// Command pangeacore-conformance lets the Electron app's unchanged tests run
// against daemon/desktopcore. It reads one JSON request per line on stdin and
// writes one JSON reply per line on stdout, handling requests concurrently.
// It exits when stdin closes. See apps/desktop/conformance.
package main

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"os"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

func main() {
	// Logs go to stderr, which the adapter forwards; stdout is the protocol.
	log.SetOutput(os.Stderr)
	session := desktopcore.NewConformance()
	out := json.NewEncoder(os.Stdout)
	var writeMu sync.Mutex
	var wg sync.WaitGroup

	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadBytes('\n')
		if len(line) > 0 {
			var req desktopcore.ConformanceRequest
			if jsonErr := json.Unmarshal(line, &req); jsonErr != nil {
				log.Printf("bad request line: %v", jsonErr)
			} else {
				wg.Add(1)
				go func() {
					defer wg.Done()
					reply := session.Handle(req)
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
