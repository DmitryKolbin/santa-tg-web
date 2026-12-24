package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
)

const (
	linkTTL = 10 * time.Minute
	// telegramWebOrigin downloads files on behalf of Mini Apps in web clients.
	telegramWebOrigin = "https://web.telegram.org"
)

func (s *Server) file(w http.ResponseWriter, r *http.Request, actor santa.Actor) {
	file, err := s.svc.File(r.Context(), actor, r.PathValue("key"))
	if err != nil {
		writeError(w, err)
		return
	}
	serveFile(w, r, file)
}

// fileLink issues a short-lived link for Telegram's downloader, which cannot
// send the Authorization header. The link does not identify the user, since
// santas must stay anonymous even if it is shared.
func (s *Server) fileLink(r *http.Request, actor santa.Actor) (any, error) {
	key := r.PathValue("key")
	if _, err := s.svc.File(r.Context(), actor, key); err != nil {
		return nil, err
	}
	expires := strconv.FormatInt(time.Now().Add(linkTTL).Unix(), 10)
	query := url.Values{"expires": {expires}, "signature": {hex.EncodeToString(s.signFile(key, expires))}}
	return struct {
		Path string `json:"path"`
	}{"/api/download/" + url.PathEscape(key) + "?" + query.Encode()}, nil
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Access-Control-Allow-Origin", telegramWebOrigin)
	key, expires := r.PathValue("key"), r.URL.Query().Get("expires")
	signature, err := hex.DecodeString(r.URL.Query().Get("signature"))
	if err != nil || !hmac.Equal(signature, s.signFile(key, expires)) {
		writeError(w, httpError{http.StatusForbidden, "Ссылка недействительна"})
		return
	}
	if stamp, err := strconv.ParseInt(expires, 10, 64); err != nil || time.Now().Unix() > stamp {
		writeError(w, httpError{http.StatusForbidden, "Ссылка устарела"})
		return
	}
	file, err := s.svc.LinkedFile(r.Context(), key)
	if err != nil {
		writeError(w, err)
		return
	}
	serveFile(w, r, file)
}

func (s *Server) signFile(key, expires string) []byte {
	mac := hmac.New(sha256.New, []byte(s.token))
	mac.Write([]byte("file-download\n" + key + "\n" + expires))
	return mac.Sum(nil)
}

func serveFile(w http.ResponseWriter, r *http.Request, file santa.Download) {
	f, err := os.Open(file.Path)
	if err != nil {
		writeError(w, httpError{http.StatusNotFound, "Файл недоступен"})
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeError(w, err)
		return
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": file.Name})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", file.MIME)
	w.Header().Set("Content-Disposition", disposition)
	http.ServeContent(w, r, file.Name, info.ModTime(), f)
}
