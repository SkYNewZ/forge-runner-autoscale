package driver

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

func Push(endpoint, token, user, link, message string) error {
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.PostForm(endpoint, url.Values{"token": {token}, "user": {user}, "url": {link}, "title": {"Forge Runner Autoscale"}, "message": {message}})
	if err != nil {
		return errors.New("pushover unavailable")
	}
	defer res.Body.Close()
	var body struct{ Status int }
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&body) != nil || body.Status != 1 {
		return errors.New("pushover rejected notification")
	}
	return nil
}
