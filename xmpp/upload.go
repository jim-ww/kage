package xmpp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/disco/items"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/upload"
)

// progressReader wraps an io.Reader, calling onProgress after every Read
// with cumulative bytes read so far and the (already-known) total. Left as a
// thin, unthrottled callback deliberately - throttling how often that's
// turned into UI updates is the caller's job, not this type's.
type progressReader struct {
	io.Reader
	total      int64
	sent       int64
	onProgress func(sent, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.Reader.Read(b)
	p.sent += int64(n)
	if p.onProgress != nil {
		p.onProgress(p.sent, p.total)
	}
	return n, err
}

// UploadFile uploads path using XEP-0363 HTTP File Upload and returns the
// service's download URL. The caller sends that URL as a normal message, which
// is both widely interoperable and lets recipients without attachment support
// still access the file.
func (c *Client) UploadFile(ctx context.Context, path string, onProgress func(sent, total int64)) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("statting %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("opening %q: %w", path, err)
	}
	defer f.Close()
	return c.Upload(ctx, filepath.Base(path), f, info.Size(), onProgress)
}

// uploadStallTimeout is how long an upload may go without a byte taken, or
// its last one answered: a long one that moves isn't cut off.
var uploadStallTimeout = 2 * time.Minute

var errUploadStalled = errors.New("the upload service stopped responding")

// Upload uploads size bytes of body as a file called name, like UploadFile.
// onProgress, if non-nil, is called with cumulative bytes sent as the PUT
// streams (not for the earlier disco/slot negotiation, which is
// comparatively instant).
func (c *Client) Upload(ctx context.Context, name string, body io.Reader, size int64, onProgress func(sent, total int64)) (string, error) {
	if size > int64(^uint(0)>>1) {
		return "", fmt.Errorf("%q is too large to upload", name)
	}
	// Service discovery and slot negotiation are tiny XMPP round trips. Keep
	// them tightly bounded so a server that does not implement XEP-0363 cannot
	// leave the UI waiting forever before the HTTP transfer even begins.
	streamCtx, unbind := c.bound(ctx)
	defer unbind()
	discoveryCtx, cancelDiscovery := context.WithTimeout(streamCtx, uploadWalkTimeout)
	defer cancelDiscovery()
	service, maxSize, err := c.uploadService(discoveryCtx)
	if err != nil {
		return "", err
	}
	if maxSize > 0 && size > maxSize {
		return "", fmt.Errorf("%w: %q is larger than the upload service's limit of %d bytes", ErrUploadUnavailable, name, maxSize)
	}
	contentType := mime.TypeByExtension(filepath.Ext(name))
	slot, err := upload.GetSlot(discoveryCtx, upload.File{
		Name: name,
		Size: int(size),
		Type: contentType,
	}, service, c.session)
	if err != nil {
		return "", fmt.Errorf("requesting upload slot: %w", err)
	}
	if err := checkSlot(slot); err != nil {
		return "", err
	}
	if err := putFile(ctx, slot, body, size, contentType, onProgress); err != nil {
		return "", err
	}
	c.mu.Lock()
	if h := slot.GetURL.Hostname(); !slices.Contains(c.uploadGetHosts, h) {
		c.uploadGetHosts = append(c.uploadGetHosts, h)
	}
	c.mu.Unlock()
	return slot.GetURL.String(), nil
}

// putFile PUTs body to slot, giving up once nothing's moved for
// uploadStallTimeout.
func putFile(ctx context.Context, slot upload.Slot, body io.Reader, size int64, contentType string, onProgress func(sent, total int64)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(uploadStallTimeout, func() { cancel(errUploadStalled) })
	defer stalled.Stop()
	body = &progressReader{Reader: body, total: size, onProgress: func(sent, total int64) {
		stalled.Reset(uploadStallTimeout)
		if onProgress != nil {
			onProgress(sent, total)
		}
	}}
	req, err := putRequest(ctx, slot, body, size, contentType)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if context.Cause(ctx) == errUploadStalled {
			err = errUploadStalled
		}
		return fmt.Errorf("uploading file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("upload failed: HTTP %d", resp.StatusCode)
	}
	return nil
}

// UploadHosts is the hosts the account's own server serves uploads from,
// as far as known: its upload service's domain, and the host of every
// download URL an upload of ours got.
func (c *Client) UploadHosts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	hosts := slices.Clone(c.uploadGetHosts)
	if c.uploadSvcSet && c.uploadSvcErr == nil {
		if d := c.uploadSvc.Domainpart(); d != "" && !slices.Contains(hosts, d) {
			hosts = append(hosts, d)
		}
	}
	return hosts
}

// checkSlot refuses a slot without both URLs, or either not HTTPS
// (XEP-0363 §4): the file would cross the network readable.
func checkSlot(slot upload.Slot) error {
	if slot.PutURL == nil || slot.GetURL == nil {
		return fmt.Errorf("upload service returned an incomplete slot")
	}
	if slot.PutURL.Scheme != "https" || slot.GetURL.Scheme != "https" {
		return fmt.Errorf("upload service offered a slot not over HTTPS")
	}
	return nil
}

// putRequest is the HTTP PUT uploading size bytes of body to slot, with
// the headers it allows, newlines stripped (XEP-0363 §4).
func putRequest(ctx context.Context, slot upload.Slot, body io.Reader, size int64, contentType string) (*http.Request, error) {
	req, err := slot.Put(ctx, body)
	if err != nil {
		return nil, fmt.Errorf("creating upload request: %w", err)
	}
	// slot.Put leaves Header nil for a slot without <header/>s.
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	noNewlines := strings.NewReplacer("\r", "", "\n", "")
	for _, vs := range req.Header {
		for i, v := range vs {
			vs[i] = noNewlines.Replace(v)
		}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// NewRequest cannot infer a length from an *os.File. Supplying it avoids
	// chunked transfer encoding, which a number of XEP-0363 services reject or
	// wait on indefinitely.
	req.ContentLength = size
	return req, nil
}

// uploadService returns the JID of the account domain's XEP-0363 HTTP upload
// component and its max-file-size (0 if none), discovered via a disco walk the
// first time this is called and cached on c afterward - including a cached
// failure, so a server that just doesn't offer upload isn't re-walked on every
// single file send. Callers at the same time share one walk.
func (c *Client) uploadService(ctx context.Context) (jid.JID, int64, error) {
	c.uploadWalk.Lock()
	defer c.uploadWalk.Unlock()
	c.mu.Lock()
	if c.uploadSvcSet {
		svc, maxSize, err := c.uploadSvc, c.uploadMax, c.uploadSvcErr
		c.mu.Unlock()
		return svc, maxSize, err
	}
	c.mu.Unlock()

	svc, maxSize, err := c.discoverUploadService(ctx)

	// A timeout or a broken stream is transient - the service may just have
	// been slow to answer this once. Only cache a definitive result, so a
	// slow disco walk doesn't permanently disable uploads for the rest of
	// the session.
	if err == nil || errors.Is(err, ErrUploadUnavailable) {
		c.mu.Lock()
		c.uploadSvc, c.uploadMax, c.uploadSvcErr, c.uploadSvcSet = svc, maxSize, err, true
		c.mu.Unlock()
	}

	return svc, maxSize, err
}

// PrefetchUploadService finds the upload service ahead of the first file
// sent, so that send doesn't wait for the disco walk.
func (c *Client) PrefetchUploadService(ctx context.Context) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	ctx, cancelWalk := context.WithTimeout(ctx, uploadWalkTimeout)
	defer cancelWalk()
	if _, _, err := c.uploadService(ctx); err != nil {
		slog.Debug("prefetching the upload service", "jid", c.JID.String(), "err", err)
	}
}

// inheritUploadService takes prev's upload service, if it found one: the
// server's components don't change with a reconnect.
func (c *Client) inheritUploadService(prev *Client) {
	prev.mu.Lock()
	svc, maxSize, err, set := prev.uploadSvc, prev.uploadMax, prev.uploadSvcErr, prev.uploadSvcSet
	hosts := slices.Clone(prev.uploadGetHosts)
	prev.mu.Unlock()
	c.mu.Lock()
	c.uploadSvc, c.uploadMax, c.uploadSvcErr, c.uploadSvcSet = svc, maxSize, err, set
	c.uploadGetHosts = hosts
	c.mu.Unlock()
}

const (
	// uploadWalkTimeout bounds a whole upload-service discovery.
	uploadWalkTimeout = 40 * time.Second
	// uploadItemTimeout bounds asking one of the domain's items what it is:
	// one that never answers mustn't hold up the rest.
	uploadItemTimeout = 5 * time.Second
)

func (c *Client) discoverUploadService(ctx context.Context) (jid.JID, int64, error) {
	root := c.JID.Domain()
	// XEP-0030 advertises HTTP-upload components as items of the account's
	// domain. Query items first: asking the domain for its own info before
	// this is unnecessary and some otherwise-working servers don't answer
	// that query promptly, making attachment sends appear stuck.
	iter := disco.FetchItems(ctx, items.Item{JID: root}, c.session)
	var services []items.Item
	for iter.Next() {
		services = append(services, iter.Item())
	}
	if err := iter.Err(); err != nil {
		_ = iter.Close()
		return jid.JID{}, 0, fmt.Errorf("discovering upload service: %w", err)
	}
	// A disco item iterator holds the session response open. Mellium requires
	// it to be closed before starting another IQ request on that session.
	if err := iter.Close(); err != nil {
		return jid.JID{}, 0, fmt.Errorf("closing upload-service discovery: %w", err)
	}

	// Every item is asked at once: one at a time, a server with many
	// components (gateways, pubsub services) takes a round trip each before
	// the upload one is reached. The first that offers upload is taken.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		item items.Item
		info disco.Info
		err  error
	}
	answers := make(chan answer, len(services))
	for _, item := range services {
		go func() {
			itemCtx, cancelItem := context.WithTimeout(ctx, uploadItemTimeout)
			defer cancelItem()
			info, err := disco.GetInfo(itemCtx, item.Node, item.JID, c.session)
			answers <- answer{item, info, err}
		}()
	}
	unanswered := 0
	for range services {
		a := <-answers
		if a.err != nil {
			slog.Debug("upload discovery: failed to get info", "service", a.item.JID, "err", a.err)
			unanswered++
			continue
		}
		if supportsUpload(a.info) {
			slog.Debug("upload discovery: found", "service", a.item.JID)
			return a.item.JID, uploadMaxSize(a.info), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return jid.JID{}, 0, fmt.Errorf("upload discovery on %s: %w", root, err)
	}
	// Not cached as unavailable: the upload service may be among those that
	// didn't answer this time.
	if unanswered > 0 {
		return jid.JID{}, 0, fmt.Errorf("no upload service found on %s; %d of its %d services didn't answer", root, unanswered, len(services))
	}
	return jid.JID{}, 0, fmt.Errorf("%w: no XEP-0363 HTTP upload service advertised by %s", ErrUploadUnavailable, root)
}

// ErrUploadUnavailable is why a file can't be uploaded at all: the server
// has no upload service, or the file is over its limit.
var ErrUploadUnavailable = errors.New("the server doesn't take this file")

func supportsUpload(info disco.Info) bool {
	for _, feature := range info.Features {
		if feature.Var == upload.NS {
			return true
		}
	}
	return false
}

// uploadMaxSize is the max-file-size an upload service gives in its
// disco#info form (XEP-0363 §3), or 0 if it gives none.
func uploadMaxSize(info disco.Info) int64 {
	for i := range info.Form {
		f := &info.Form[i]
		if typ, _ := f.GetString("FORM_TYPE"); typ != upload.NS {
			continue
		}
		if v, ok := f.GetString("max-file-size"); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}
