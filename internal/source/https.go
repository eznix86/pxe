package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var (
	errNotHTTPS = errors.New("refusing plain HTTP: this needs HTTPS on every hop")
	errUnusable = errors.New("not usable")
)

const maxListing = 4 << 20

var (
	versionPattern = regexp.MustCompile(`^\d+(\.\d+)*$`)
	sumPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func HTTPSOnly(client *http.Client) *http.Client {
	only := *client
	only.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errNotHTTPS
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &only
}

func Do(ctx context.Context, client *http.Client, method, url string, httpsOnly bool) (*http.Response, error) {
	if httpsOnly {
		if !strings.HasPrefix(url, "https://") {
			return nil, fmt.Errorf("get %s: %w", url, errNotHTTPS)
		}
		client = HTTPSOnly(client)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := within(client, req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		err := fmt.Errorf("get %s: %d %s", url, res.StatusCode, http.StatusText(res.StatusCode))
		if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone {
			err = fmt.Errorf("%w: %w", err, errUnusable)
		}
		return nil, err
	}
	return res, nil
}

func text(ctx context.Context, client *http.Client, url string) (string, error) {
	res, err := Do(ctx, client, http.MethodGet, url, true)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxListing))
	return string(raw), err
}

func checksumList(listing string) map[string]string {
	sums := map[string]string{}
	for line := range strings.SplitSeq(listing, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && sumPattern.MatchString(strings.ToLower(fields[0])) {
			sums[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
		}
	}
	return sums
}

func published(sums map[string]string, name, listing string) (string, error) {
	sum, ok := sums[name]
	if !ok {
		return "", fmt.Errorf("no checksum for %s in %s: %w", name, listing, errUnusable)
	}
	return sum, nil
}
