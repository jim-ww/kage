package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/upload"
)

func TestProgressReaderReportsCumulativeBytes(t *testing.T) {
	data := strings.Repeat("x", 100)
	var calls [][2]int64
	r := &progressReader{
		Reader: strings.NewReader(data),
		total:  int64(len(data)),
		onProgress: func(sent, total int64) {
			calls = append(calls, [2]int64{sent, total})
		},
	}

	buf := make([]byte, 30)
	var gotTotal int
	for {
		n, err := r.Read(buf)
		gotTotal += n
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
	}

	if gotTotal != len(data) {
		t.Fatalf("read %d bytes, want %d", gotTotal, len(data))
	}
	if len(calls) == 0 {
		t.Fatal("onProgress was never called")
	}
	last := calls[len(calls)-1]
	if last[0] != int64(len(data)) || last[1] != int64(len(data)) {
		t.Fatalf("final progress call = %v, want sent=total=%d", last, len(data))
	}
	// sent must be non-decreasing across calls.
	for i := 1; i < len(calls); i++ {
		if calls[i][0] < calls[i-1][0] {
			t.Fatalf("sent went backwards: %v then %v", calls[i-1], calls[i])
		}
	}
}

// TestPutRequestHeaders checks the PUT carries the slot's allowed headers
// with newlines stripped, in order, and no others (XEP-0363 §4).
func TestPutRequestHeaders(t *testing.T) {
	raw := `<slot xmlns="urn:xmpp:http:upload:0"><put url="https://up.example/put/a.jpg">` +
		`<header name="Authorization">Basic
 Zm9vOmJhcg==</header>` +
		`<header name="Cookie">a=1</header><header name="cookie">b=2</header>` +
		`<header name="X-Evil">1</header></put><get url="https://up.example/get/a.jpg"/></slot>`
	var slot upload.Slot
	if err := xml.Unmarshal([]byte(raw), &slot); err != nil {
		t.Fatal(err)
	}
	req, err := putRequest(context.Background(), slot, strings.NewReader("abc"), 3, "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("Authorization"); got != "Basic Zm9vOmJhcg==" {
		t.Errorf("Authorization = %q", got)
	}
	if got := req.Header.Values("Cookie"); !slices.Equal(got, []string{"a=1", "b=2"}) {
		t.Errorf("Cookie = %q", got)
	}
	if req.Header.Get("X-Evil") != "" || req.Header.Get("Content-Type") != "image/jpeg" || req.ContentLength != 3 {
		t.Errorf("headers %v, length %d", req.Header, req.ContentLength)
	}
}

// TestCheckSlotHTTPS checks a slot is used only over HTTPS (XEP-0363 §4).
func TestCheckSlotHTTPS(t *testing.T) {
	for _, tc := range []struct {
		put, get string
		ok       bool
	}{
		{"https://up.example/p", "https://up.example/g", true},
		{"http://up.example/p", "https://up.example/g", false},
		{"https://up.example/p", "http://up.example/g", false},
		{"", "https://up.example/g", false},
	} {
		var slot upload.Slot
		raw := `<slot xmlns="urn:xmpp:http:upload:0"><put url="` + tc.put + `"/><get url="` + tc.get + `"/></slot>`
		if err := xml.Unmarshal([]byte(raw), &slot); err != nil {
			t.Fatal(err)
		}
		if err := checkSlot(slot); (err == nil) != tc.ok {
			t.Errorf("checkSlot(put %q, get %q) = %v", tc.put, tc.get, err)
		}
	}
}

// TestUploadMaxSize checks an upload service's size limit is read from its
// disco#info form (XEP-0363 §3), and only from that form.
func TestUploadMaxSize(t *testing.T) {
	for _, tc := range []struct {
		name, forms string
		want        int64
	}{
		{"none", ``, 0},
		{"limit", `<x xmlns="jabber:x:data" type="result"><field var="FORM_TYPE" type="hidden"><value>urn:xmpp:http:upload:0</value></field><field var="max-file-size"><value>5242880</value></field></x>`, 5242880},
		{"another form's", `<x xmlns="jabber:x:data" type="result"><field var="FORM_TYPE" type="hidden"><value>urn:xmpp:other</value></field><field var="max-file-size"><value>10</value></field></x>`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var info disco.Info
			raw := `<query xmlns="http://jabber.org/protocol/disco#info"><identity category="store" type="file"/><feature var="urn:xmpp:http:upload:0"/>` + tc.forms + `</query>`
			if err := xml.Unmarshal([]byte(raw), &info); err != nil {
				t.Fatal(err)
			}
			if got := uploadMaxSize(info); got != tc.want {
				t.Errorf("uploadMaxSize = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestUploadStall: an upload slower than the timeout goes through as long as
// it moves, and one whose service stops answering is given up.
func TestUploadStall(t *testing.T) {
	defer func(d time.Duration) { uploadStallTimeout = d }(uploadStallTimeout)
	uploadStallTimeout = 200 * time.Millisecond
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/stuck" {
			<-release
		}
	}))
	defer srv.Close()
	defer close(release)
	put := func(path string) error {
		u, _ := url.Parse(srv.URL + path)
		return putFile(t.Context(), http.DefaultClient, upload.Slot{PutURL: u}, &slowReader{left: 8}, 8, "", nil)
	}
	if err := put("/slow"); err != nil {
		t.Errorf("a slow upload: %v", err)
	}
	if err := put("/stuck"); !errors.Is(err, errUploadStalled) {
		t.Errorf("a stuck upload: %v, want it given up", err)
	}
}

// slowReader gives a byte every 50ms.
type slowReader struct{ left int }

func (r *slowReader) Read(b []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	r.left--
	time.Sleep(50 * time.Millisecond)
	b[0] = 'x'
	return 1, nil
}
