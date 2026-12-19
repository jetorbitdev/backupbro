package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Ping hits a healthchecks.io-style URL: GET url on success, url+"/fail" on
// failure. The request is limited to 10 seconds.
func Ping(ctx context.Context, url string, fail bool) error {
	target := strings.TrimSpace(url)
	if target == "" {
		return errors.New("URL healthcheck belum diisi")
	}
	if fail {
		target = strings.TrimRight(target, "/") + "/fail"
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return errors.New("URL healthcheck tidak valid")
	}
	req.Header.Set("User-Agent", "BackupBro")
	resp, err := HTTPClient.Do(req)
	if err != nil {
		// Ping URLs embed a check UUID that acts as a credential.
		return scrub(transportError("healthcheck", err), strings.TrimSpace(url))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxRespBody))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("Healthcheck membalas dengan status HTTP %d", resp.StatusCode)
	}
	return nil
}
