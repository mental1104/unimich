package futobackend

import (
	"errors"
	"net/url"
	"strconv"
)

// checkFetchURL 保留参照 v24.22.1 fetch 对 URL 凭据及标准拒绝端口的限制，失败前不发送 Cookie 或连接目标。
// u 必须是 HTTP(S) URL；空 userinfo 按 WHATWG URL 规范移除，不变成 Go 自动 BasicAuth。
func checkFetchURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return errors.New("invalid backup provider URL")
	}
	if u.User != nil {
		password, _ := u.User.Password()
		if u.User.Username() != "" || password != "" {
			return errors.New("backup provider URL credentials are not allowed")
		}
		u.User = nil
	}
	port := u.Port()
	if port != "" {
		number, e := strconv.Atoi(port)
		if e != nil || number > 65535 {
			return errors.New("invalid backup provider port")
		}
		port = strconv.Itoa(number)
	}
	switch port {
	case "1", "7", "9", "11", "13", "15", "17", "19", "20",
		"21", "22", "23", "25", "37", "42", "43", "53", "69",
		"77", "79", "87", "95", "101", "102", "103", "104", "109",
		"110", "111", "113", "115", "117", "119", "123", "135", "137",
		"139", "143", "161", "179", "389", "427", "465", "512", "513",
		"514", "515", "526", "530", "531", "532", "540", "548", "554",
		"556", "563", "587", "601", "636", "989", "990", "993", "995",
		"1719", "1720", "1723", "2049", "3659", "4045", "4190", "5060", "5061",
		"6000", "6566", "6665", "6666", "6667", "6668", "6669", "6679", "6697",
		"10080":
		return errors.New("backup provider port is blocked by fetch")
	}
	return nil
}
