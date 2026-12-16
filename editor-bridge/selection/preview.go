package selection

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// 仅代理已知预览端点。禁止携带鉴权跨域跳转，视频按播放器的单区间请求读取。
func (s Client) Preview(ctx context.Context, id string, video bool, interval string, w http.ResponseWriter) error {
	if !uuid.MatchString(id) || len(interval) > 100 || strings.Contains(interval, ",") {
		return errors.New("invalid preview request")
	}
	path := "thumbnail?size=preview"
	if video {
		path = "video/playback"
	}
	client := http.Client{Timeout: 2 * time.Hour, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "GET", s.base+"/api/assets/"+id+"/"+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("x-api-key", s.key)
		if interval != "" {
			req.Header.Set("Range", interval)
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		if video && attempt == 0 && (res.StatusCode == 404 || strings.Contains(strings.ToLower(res.Header.Get("Content-Type")), "mpegurl")) {
			res.Body.Close()
			path = "original"
			continue
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			res.Body.Close()
			location, err := res.Location()
			if err != nil || location.Host != req.URL.Host || location.Scheme != req.URL.Scheme || (location.Path != "/api/assets/"+id+"/original" && location.Path != "/api/assets/"+id+"/video/original") || !video {
				return errors.New("invalid redirect")
			}
			path = "original"
			continue
		}
		defer res.Body.Close()
		mime := res.Header.Get("Content-Type")
		if (res.StatusCode != 200 && res.StatusCode != 206) || !(video && strings.HasPrefix(mime, "video/") || !video && strings.HasPrefix(mime, "image/")) {
			return errors.New("invalid preview response")
		}
		for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
			if v := res.Header.Get(k); v != "" {
				w.Header().Set(k, v)
			}
		}
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
		return nil
	}
	return errors.New("preview unavailable")
}
