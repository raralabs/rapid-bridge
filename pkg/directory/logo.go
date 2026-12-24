package directory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"strings"
)

// CheckLogo is whether data is the picture l describes and follows the
// rules: PNG, square, 128 to 512 pixels, at most 64 KB.
func CheckLogo(l Logo, data []byte) error {
	if len(data) > MaxLogoSize || int64(len(data)) != l.Size {
		return errors.New("the logo's size is wrong")
	}
	if sum := sha256.Sum256(data); !strings.EqualFold(hex.EncodeToString(sum[:]), l.SHA256) {
		return errors.New("the logo's SHA-256 is wrong")
	}
	c, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if c.Width != c.Height || c.Width < MinLogoPixels || c.Width > MaxLogoPixels {
		return fmt.Errorf("the logo is %d x %d", c.Width, c.Height)
	}
	return nil
}

func (c *Client) Logo(ctx context.Context, l Logo) ([]byte, error) {
	// A directory on this PC, for trying things out, has no https.
	if err := checkHTTPS(l.URL); err != nil && !strings.HasPrefix(l.URL, strings.TrimRight(c.Base, "/")+"/") {
		return nil, err
	}
	if l.Size <= 0 || l.Size > MaxLogoSize {
		return nil, errors.New("the logo's size is wrong")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL, nil)
	if err != nil {
		return nil, err
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxLogoSize+1))
	if err != nil {
		return nil, err
	}
	return data, CheckLogo(l, data)
}
