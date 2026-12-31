package server

import (
	"crypto/rand"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// The guard keeps other web pages and other PCs away. Listening on 127.0.0.1 stops the other PCs. A web page open in the
// same browser can still send requests here:
//   - under its own name made to point to 127.0.0.1: Host is then not ours;
//   - as another site: the browser says so in Origin (every write) and in Sec-Fetch-Site (every request);
//   - in both cases without the session cookie, which only the page opened by the program can get.
//
// http.CrossOriginProtection is not enough: it lets every read through, and writes that carry neither header.

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; object-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin") // "no-referrer" makes some writes leave with "Origin: null"
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store") // the interface sets its own

		if r.Host != s.address && r.Host != "localhost:"+s.port {
			s.refuse(w, r, http.StatusMisdirectedRequest, "host")
			return
		}
		origins := r.Header.Values("Origin")
		read := r.Method == http.MethodGet || r.Method == http.MethodHead
		if len(origins) > 1 || len(origins) == 1 && origins[0] != "http://"+r.Host || len(origins) == 0 && !read {
			s.refuse(w, r, http.StatusForbidden, "origin")
			return
		}
		for _, site := range r.Header.Values("Sec-Fetch-Site") {
			if site != "same-origin" && site != "none" {
				s.refuse(w, r, http.StatusForbidden, "site")
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !(r.Method == http.MethodPost && r.URL.Path == sessionPath) {
			if !s.hasSession(r) {
				f := fault.New("session.needed", nil)
				s.logRequest(r, f)
				s.writeFault(w, http.StatusUnauthorized, f)
				return
			}
			s.seen()
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) refuse(w http.ResponseWriter, r *http.Request, status int, why string) {
	f := fault.New("request.refused", nil, "why", why)
	s.logRequest(r, f)
	s.writeFault(w, status, f)
}

func (s *Server) hasSession(r *http.Request) bool {
	for _, cookie := range r.CookiesNamed(s.cookieName()) {
		if same(cookie.Value, s.session) {
			return true
		}
	}
	return false
}

// The cookies of 127.0.0.1 are shared by all its ports: the name tells ours from those of another program.
func (s *Server) cookieName() string { return "omnitalon_" + s.port }

// openSession gives the cookie to the page that holds the token of the address opened by the program. A token serves once:
// the next one is given to onToken, for the next page to open.
func (s *Server) openSession(w http.ResponseWriter, r *http.Request) {
	body, err := decode[struct {
		Token string `json:"token"`
	}](r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.tokenMu.Lock()
	valid := same(body.Token, s.token)
	if valid {
		// The token that a second start reads must stay the valid one: without a new one written there, the old one serves again.
		next := rand.Text()
		if err := s.onToken(s.address, next); err != nil {
			s.logRequest(r, err)
		} else {
			s.token = next
		}
	}
	s.tokenMu.Unlock()
	// A second tab opened with the same token gains nothing when it has the cookie of the first. When both load together it does
	// not have it yet: the page reads a route again a moment after this 401.
	if !valid && !s.hasSession(r) {
		f := fault.New("session.needed", nil)
		s.logRequest(r, f)
		s.writeFault(w, http.StatusUnauthorized, f)
		return
	}
	s.seen()
	s.logf("a page opens: %.200s", r.UserAgent())
	// The path keeps the cookie away from the pages of the other programs of 127.0.0.1, the launched model for one.
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: s.session, Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func same(got, want string) bool { return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1 }
