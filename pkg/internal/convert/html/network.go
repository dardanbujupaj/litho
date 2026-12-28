package html

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Errors of the network resources. They end up in warning messages.
var (
	errNoNetwork          = errors.New("no HTTP client is given to fetch it")
	errFileURL            = errors.New("file: URLs are never fetched")
	errFormatUnsupported  = errors.New("the image format is not decoded")
	errStylesheetMIMEType = errors.New("the stylesheet is not served as text/css")
)

// httpStatusError is a response whose status is outside 2xx.
type httpStatusError struct{ code int }

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("the server answered %d %s", e.code, http.StatusText(e.code))
}

// networkCode returns the warning code of a network error, false for an
// error that is not one.
func networkCode(err error) (warn.Code, bool) {
	var status *httpStatusError
	switch {
	case errors.Is(err, errNoNetwork):
		return warn.ResourceNoNetwork, true
	case errors.As(err, &status):
		return warn.ResourceHTTPStatus, true
	case errors.Is(err, errFileURL):
		return warn.ResourceRefused, true
	case errors.Is(err, errFormatUnsupported):
		return warn.PictureFormatUnsupported, true
	}
	return warn.Code{}, false
}

// isNetworkURL reports an http or https URL, the schemes
// [Options.HTTPClient] fetches.
func isNetworkURL(u string) bool {
	p, err := url.Parse(u)
	return err == nil && isNetworkScheme(p.Scheme)
}

// isNetworkScheme reports the http and https schemes, in any case (RFC
// 3986, 3.1: schemes are case-insensitive).
func isNetworkScheme(scheme string) bool {
	return strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

// documentBase returns the URL the document resolves its references
// against before any <base>: base when it is an http or https URL, without
// its fragment, else [documentURL], the root of [Options.Resources].
func documentBase(base string) string {
	p, err := url.Parse(base)
	if err != nil || !isNetworkScheme(p.Scheme) || p.Host == "" {
		return documentURL
	}
	p.Fragment, p.RawFragment = "", ""
	return p.String()
}

// fetched is what one fetch returned: the bytes, the media type of the
// response's Content-Type, "" when it has none or the resource is not
// fetched over HTTP, and the URL the bytes came from after redirects.
type fetched struct {
	data      []byte
	mediaType string
	url       string
}

// fetchAbsolute fetches p, an absolute URL with a scheme or a host: an
// http or https one through the client, a file: one never, any other
// refused.
func (r *resources) fetchAbsolute(ctx context.Context, p *url.URL) ([]byte, error) {
	switch {
	case isNetworkScheme(p.Scheme):
		f, err := r.fetchNetwork(ctx, p.String())
		if err != nil {
			return nil, err
		}
		return f.data, nil
	case strings.EqualFold(p.Scheme, "file"):
		return nil, errFileURL
	}
	return nil, errAbsoluteURL
}

// fetchTyped is [resources.fetch] with the response's media type and
// final URL, for a stylesheet or a picture that needs them.
func (r *resources) fetchTyped(ctx context.Context, u string) (fetched, error) {
	if r.sealedOut(u) {
		return fetched{}, errSealed
	}
	if isNetworkURL(u) && r.file(u) == "" {
		return r.fetchNetwork(ctx, u)
	}
	data, err := r.fetch(ctx, u)
	return fetched{data: data, url: u}, err
}

// fetchNetwork fetches u, an http or https URL, through the client with
// ctx, once per conversion: a URL named again returns what the first fetch
// returned. The body and the request are charged to the memory budget as long
// as they are remembered; a status outside 2xx is an [httpStatusError]. Redirects, cookies, headers,
// timeouts and the hosts reached are the client's.
func (r *resources) fetchNetwork(ctx context.Context, u string) (fetched, error) {
	if err := ctx.Err(); err != nil {
		return fetched{}, err
	}
	if r.client == nil {
		return fetched{}, errNoNetwork
	}
	r.mu.Lock()
	if res, ok := r.network[u]; ok {
		r.mu.Unlock()
		return res.f, res.err
	}
	r.mu.Unlock()

	f, err := r.request(ctx, u)
	mem, held := limits.BudgetFrom(ctx), pictureCost+int64(len(f.data))
	if refused := mem.Err(); refused != nil {
		return fetched{}, refused
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fetched{}, ctxErr
	}
	if err := mem.ChargeUnits(1, held, "resources"); err != nil {
		return fetched{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lasting {
		mem.Keep(held)
	}
	r.network[u] = networkResult{f: f, err: err}
	return f, err
}

// request sends one GET for u and reads its body.
func (r *resources) request(ctx context.Context, u string) (fetched, error) {
	defer limits.Outside(ctx)()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fetched{}, fmt.Errorf("requesting %s: %w", shownURL(u), shownErr(err))
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return fetched{}, fmt.Errorf("fetching: %w", shownErr(err))
	}
	defer resp.Body.Close() // read-only: a close error loses nothing
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fetched{}, &httpStatusError{code: resp.StatusCode}
	}
	data, err := readRoom(ctx, resp.Body)
	if err != nil {
		return fetched{}, fmt.Errorf("reading the response of %s: %w", shownURL(u), shownErr(err))
	}
	f := fetched{data: data, url: u}
	if resp.Request != nil && resp.Request.URL != nil {
		// The resource's URL is the response's, after redirects (Fetch
		// Standard, 2.2.6, response URL).
		f.url = resp.Request.URL.String()
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err == nil {
			f.mediaType = mt
		}
	}
	return f, nil
}

// networkResult is a cached fetch over HTTP.
type networkResult struct {
	f   fetched
	err error
}
