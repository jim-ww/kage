// Command helper acts as the other side of a devtest/tui scenario, against
// the harness's own Prosody:
//
//	helper seed                 roster alice <-> bob and carol, both ways
//	helper send FROM TO BODY    log FROM in, send BODY to TO, log out
//	helper sendfile FROM TO URL the same, URL marked as a file (XEP-0066)
//	helper find TEXT            where TEXT shows in the capture on stdin, as "X Y"
//	helper same W H A B         exit 0 if captures A and B look the same
//
// FROM/TO are local parts (alice, bob, carol) of @localhost accounts whose
// password is the local part followed by "pw". The server's certificate is
// read from $KAGE_TUI_CERT.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jim-ww/kage/ui/uitest/grid"
	"github.com/jim-ww/kage/xmpp"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: helper seed | send FROM TO BODY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch args[0] {
	case "find":
		if len(args) != 2 {
			return fmt.Errorf("usage: helper find TEXT")
		}
		return find(args[1])
	case "same":
		if len(args) != 5 {
			return fmt.Errorf("usage: helper same W H A B")
		}
		return same(args[1:])
	case "seed":
		return seed(ctx)
	case "send", "sendfile":
		if len(args) != 4 {
			return fmt.Errorf("usage: helper send|sendfile FROM TO BODY")
		}
		c, err := login(ctx, args[1])
		if err != nil {
			return err
		}
		defer c.Close()
		var opts xmpp.SendOptions
		if args[0] == "sendfile" {
			// The body is a file's URL, marked as such (XEP-0066).
			opts.OOBURLs = []string{args[3]}
		}
		if _, err := c.Send(ctx, args[2]+"@localhost", args[3], opts); err != nil {
			return err
		}
		// Let the server take it before the stream closes.
		time.Sleep(300 * time.Millisecond)
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func login(ctx context.Context, user string) (*xmpp.Client, error) {
	pem, err := os.ReadFile(os.Getenv("KAGE_TUI_CERT"))
	if err != nil {
		return nil, fmt.Errorf("reading the server certificate: %w", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	return xmpp.Dial(ctx, user+"@localhost", user+"pw", &tls.Config{ServerName: "localhost", RootCAs: pool})
}

// seed makes bob and carol alice's contacts with presence both ways.
func seed(ctx context.Context) error {
	alice, err := login(ctx, "alice")
	if err != nil {
		return err
	}
	defer alice.Close()
	names := map[string]string{"bob": "Bob", "carol": "Carol Longname-Hyphenated"}
	for _, peer := range []string{"bob", "carol"} {
		p, err := login(ctx, peer)
		if err != nil {
			return err
		}
		if err := alice.AddContact(ctx, peer+"@localhost", names[peer]); err != nil {
			return err
		}
		if err := p.AddContact(ctx, "alice@localhost", "Alice"); err != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
		if err := p.ApproveSubscription(ctx, "alice@localhost"); err != nil {
			return err
		}
		if err := alice.ApproveSubscription(ctx, peer+"@localhost"); err != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
		p.Close()
	}
	return nil
}

// find prints the cell where text first shows in a capture-pane -e capture.
func find(text string) error {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	g := grid.FromANSI(strings.Join(lines, "\n"), 1000, len(lines))
	for y := 0; y < g.H; y++ {
		var row strings.Builder
		var cols []int
		for x := 0; x < g.W; x++ {
			c := g.At(x, y)
			if c.Width == 0 {
				continue
			}
			for range len(c.Text) {
				cols = append(cols, x)
			}
			row.WriteString(c.Text)
		}
		if i := strings.Index(row.String(), text); i >= 0 {
			fmt.Println(cols[i], y)
			return nil
		}
	}
	return fmt.Errorf("%q not on screen", text)
}

// same fails unless two captures look the same, a blinking cursor aside.
func same(args []string) error {
	var w, h int
	if _, err := fmt.Sscan(args[0]+" "+args[1], &w, &h); err != nil {
		return err
	}
	var gs [2]grid.Grid
	for i, p := range args[2:] {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		gs[i] = grid.FromANSI(strings.TrimSuffix(string(data), "\n"), w, h)
	}
	if grid.Diff(gs[0], gs[1], grid.BlinkMask(gs[0], gs[1])) != "" {
		os.Exit(1)
	}
	return nil
}
