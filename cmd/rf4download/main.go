// rf4download serves RF4 launcher releases over HTTPS with revocable tickets
// and persistent download byte budgets.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"rf4server/internal/componentupdate"
	"rf4server/internal/launcherauth"

	_ "modernc.org/sqlite"
)

const gib = int64(1) << 30

var artifactPath = regexp.MustCompile(`^/(manifest\.json|blobs/[0-9a-f]{64}\.gz|launchers/rf4start-v[0-9]+(\.[0-9]+)+\.exe)$`)

type budgets struct {
	ticketDay int64
	siteDay   int64
	siteMonth int64
}

type downloadServer struct {
	files      *os.Root
	db         *sql.DB
	limits     budgets
	rate       int64
	verifyKey  ed25519.PublicKey
	releaseKey ed25519.PublicKey
	origin     string
	slots      chan struct{}
	mu         sync.Mutex
	clients    map[string]int
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(args []string) error {
	usage := errors.New("usage: rf4download serve|issue|revoke [options]")
	if len(args) < 1 {
		return usage
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	database := flags.String("db", "/var/lib/rf4download/traffic.db", "ticket and quota database file")
	switch args[0] {
	case "serve":
		addr := flags.String("listen", ":8443", "HTTPS listening address")
		root := flags.String("root", "/srv/rf4-download", "read-only release directory")
		cert := flags.String("cert", "", "TLS certificate and chain")
		key := flags.String("key", "", "TLS private key")
		issuer := flags.String("ticket-key", "", "gateway Ed25519 public key")
		origin := flags.String("origin", "", "canonical HTTPS download origin for signed tickets")
		release := flags.String("manifest-key", "", "release Ed25519 public key for current browser downloads")
		ticketDay := flags.Int64("ticket-day", 3*gib, "download bytes per ticket per UTC day")
		siteDay := flags.Int64("site-day", 20*gib, "site download bytes per UTC day")
		siteMonth := flags.Int64("site-month", 200*gib, "site download bytes per UTC month")
		speed := flags.Int64("rate", 2<<20, "bytes/second per download")
		concurrency := flags.Int("concurrency", 6, "maximum simultaneous downloads")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *cert == "" || *key == "" || *ticketDay <= 0 || *siteDay <= 0 ||
			*siteMonth <= 0 || *speed <= 0 || *concurrency <= 0 {
			return usage
		}
		var verifyKey ed25519.PublicKey
		var audience string
		if *issuer != "" || *origin != "" {
			u, err := componentupdate.HTTPSURL(*origin)
			if err != nil || (u.Path != "" && u.Path != "/") || *issuer == "" {
				return errors.New("ticket-key and the canonical HTTPS origin must be configured together")
			}
			keyData, err := launcherauth.ReadKey(*issuer)
			if err != nil {
				return err
			}
			verifyKey, audience = ed25519.PublicKey(keyData), strings.ToLower(u.Host)
		}
		var releaseKey ed25519.PublicKey
		if *release != "" {
			if len(verifyKey) == 0 {
				return errors.New("manifest-key requires browser ticket authorization")
			}
			keyData, err := launcherauth.ReadKey(*release)
			if err != nil {
				return fmt.Errorf("manifest-key: %w", err)
			}
			releaseKey = ed25519.PublicKey(keyData)
		}
		db, err := openDB(*database)
		if err != nil {
			return err
		}
		defer db.Close()
		files, err := os.OpenRoot(*root)
		if err != nil {
			return err
		}
		defer files.Close()
		handler := &downloadServer{files: files, db: db, limits: budgets{*ticketDay, *siteDay, *siteMonth},
			rate: *speed, verifyKey: verifyKey, releaseKey: releaseKey, origin: audience,
			slots: make(chan struct{}, *concurrency), clients: make(map[string]int)}
		server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 6 * time.Second,
			IdleTimeout: 25 * time.Second, WriteTimeout: 15 * time.Minute, MaxHeaderBytes: 4096,
			TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
		return server.ListenAndServeTLS(*cert, *key)
	case "issue", "revoke":
		label := flags.String("label", "", "ticket name")
		lifetime := flags.Duration("ttl", 30*24*time.Hour, "ticket validity")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || strings.TrimSpace(*label) == "" || len(*label) > 80 ||
			*lifetime <= 0 || *lifetime > 365*24*time.Hour {
			return usage
		}
		db, err := openDB(*database)
		if err != nil {
			return err
		}
		defer db.Close()
		if args[0] == "revoke" {
			res, err := db.Exec("DELETE FROM ticket WHERE label=?", *label)
			if err == nil {
				if n, countErr := res.RowsAffected(); countErr != nil || n == 0 {
					return errors.Join(countErr, errors.New("ticket label not found"))
				}
			}
			return err
		}
		token, err := issue(db, *label, time.Now().Add(*lifetime))
		if err == nil {
			fmt.Println(token)
		}
		return err
	default:
		return usage
	}
}

func openDB(name string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", name)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout=8000;
		CREATE TABLE IF NOT EXISTS ticket(label TEXT PRIMARY KEY, digest TEXT NOT NULL UNIQUE, expires INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS usage(scope TEXT NOT NULL, period TEXT NOT NULL, bytes INTEGER NOT NULL,
			PRIMARY KEY(scope,period));
		CREATE TABLE IF NOT EXISTS used_launcher_ticket (id TEXT PRIMARY KEY, expires INTEGER NOT NULL);`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func issue(db *sql.DB, label string, expires time.Time) (string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	_, err := db.Exec("INSERT INTO ticket(label,digest,expires) VALUES(?,?,?)", label, ticketDigest(secret[:]), expires.Unix())
	return token, err
}

func ticketDigest(secret []byte) string {
	hash := sha256.Sum256(secret)
	return hex.EncodeToString(hash[:])
}

func (s *downloadServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.RawQuery != "" || !artifactPath.MatchString(r.URL.EscapedPath()) {
		http.NotFound(w, r)
		return
	}
	browser := r.Method == http.MethodPost && launcherauth.LauncherPath.MatchString(r.URL.EscapedPath())
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !browser {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now().UTC()
	scope, once, err := s.authorize(w, r, now, browser)
	if err != nil {
		http.Error(w, "download temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if scope == "" {
		s.rejectTicket(w)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	var release componentupdate.Launcher
	latest := browser && len(s.releaseKey) != 0
	if latest {
		release, err = s.currentLauncher(now)
		if err != nil {
			http.Error(w, "launcher release temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		name = "launchers/rf4start-" + release.Version + ".exe"
	}
	info, err := s.files.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		http.NotFound(w, r)
		return
	}
	file, err := s.files.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Range") != "" {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", info.Size()))
		http.Error(w, "ranges are disabled", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if r.Method != http.MethodHead {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !s.acquire(scope, ip) {
			w.Header().Set("Retry-After", "20")
			http.Error(w, "download concurrency limit reached", http.StatusTooManyRequests)
			return
		}
		defer s.release(scope, ip)
		if latest && !matchesRelease(file, info.Size(), release) {
			http.Error(w, "launcher release temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		ok, err := s.charge(r.Context(), now, scope, info.Size(), once)
		if errors.Is(err, errTicketUsed) {
			s.rejectTicket(w)
			return
		}
		if err != nil {
			http.Error(w, "download temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		if !ok {
			http.Error(w, "download byte quota reached", http.StatusTooManyRequests)
			return
		}
	}
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	if name == "manifest.json" {
		w.Header().Set("Content-Type", "application/json")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(name)))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_ = s.copy(r.Context(), w, file, info.Size())
	}
}

func (s *downloadServer) currentLauncher(now time.Time) (componentupdate.Launcher, error) {
	manifest, err := s.files.Open("manifest.json")
	if err != nil {
		return componentupdate.Launcher{}, err
	}
	defer manifest.Close()
	raw, err := io.ReadAll(io.LimitReader(manifest, componentupdate.MaxManifest+1))
	if err != nil {
		return componentupdate.Launcher{}, err
	}
	if len(raw) > componentupdate.MaxManifest {
		return componentupdate.Launcher{}, errors.New("release manifest exceeds size limit")
	}
	return componentupdate.VerifyLauncherRelease(raw, s.releaseKey, now)
}

func matchesRelease(file *os.File, size int64, release componentupdate.Launcher) bool {
	if size != release.Size {
		return false
	}
	hash := sha256.New()
	count, err := io.Copy(hash, io.LimitReader(file, release.Size+1))
	if err != nil || count != release.Size || hex.EncodeToString(hash.Sum(nil)) != release.SHA256 {
		return false
	}
	_, err = file.Seek(0, io.SeekStart)
	return err == nil
}

type oneUse struct {
	id      string
	expires int64
}

var errTicketUsed = errors.New("launcher download ticket already consumed")

func (s *downloadServer) authorize(w http.ResponseWriter, r *http.Request, now time.Time, browser bool) (string, oneUse, error) {
	if token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); browser || bearer {
		kind, lifetime := launcherauth.Files, launcherauth.FileLife
		if browser {
			kind, lifetime = launcherauth.Web, launcherauth.WebLife
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			if err := r.ParseForm(); err != nil {
				return "", oneUse{}, nil
			}
			token = r.PostForm.Get("ticket")
		} else if launcherauth.LauncherPath.MatchString(r.URL.EscapedPath()) {
			return "", oneUse{}, nil
		}
		c, err := launcherauth.Open(s.verifyKey, token, kind, s.origin, now)
		if err != nil || c.AccountID <= 0 || c.Until > now.Add(lifetime+10*time.Second).Unix() {
			return "", oneUse{}, nil
		}
		var once oneUse
		if browser {
			if c.Path != r.URL.Path || !launcherauth.ValidID(c.ID) {
				return "", oneUse{}, nil
			}
			once = oneUse{c.ID, c.Until}
		}
		return "account:" + strconv.FormatInt(c.AccountID, 10), once, nil
	}
	user, code, ok := r.BasicAuth()
	if !ok || user != "rf4" || !launcherauth.ValidID(code) {
		return "", oneUse{}, nil
	}
	raw, _ := base64.RawURLEncoding.DecodeString(code)
	digest := ticketDigest(raw)
	var expires int64
	err := s.db.QueryRowContext(r.Context(), "SELECT expires FROM ticket WHERE digest=?", digest).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && expires <= now.Unix()) {
		return "", oneUse{}, nil
	}
	return digest, oneUse{}, err
}

func (s *downloadServer) rejectTicket(w http.ResponseWriter) {
	w.Header().Add("WWW-Authenticate", componentupdate.DownloadChallenge)
	if len(s.verifyKey) != 0 {
		w.Header().Add("WWW-Authenticate", launcherauth.Challenge)
	}
	http.Error(w, "valid download ticket required", http.StatusUnauthorized)
}

func (s *downloadServer) acquire(token, ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clients[token] >= 2 || s.clients[ip] >= 2 {
		return false
	}
	select {
	case s.slots <- struct{}{}:
		s.clients[token]++
		s.clients[ip]++
		return true
	default:
		return false
	}
}

func (s *downloadServer) release(token, ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	<-s.slots
	for _, key := range []string{token, ip} {
		s.clients[key]--
		if s.clients[key] == 0 {
			delete(s.clients, key)
		}
	}
}

// Reserve the entire response before sending headers. An interrupted transfer
// keeps its reservation so retries cannot bypass the provider's byte budget.
func (s *downloadServer) charge(ctx context.Context, now time.Time, token string, size int64, once oneUse) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if once.id != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM used_launcher_ticket WHERE expires<=?", now.Unix()); err != nil {
			return false, err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO used_launcher_ticket(id,expires) VALUES(?,?) ON CONFLICT DO NOTHING", once.id, once.expires)
		if err != nil {
			return false, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		if n == 0 {
			return false, errTicketUsed
		}
	}
	day, month := now.Format("2006-01-02"), now.Format("2006-01")
	for _, cap := range []struct {
		scope, period string
		limit         int64
	}{
		{token, day, s.limits.ticketDay},
		{"site-day", day, s.limits.siteDay},
		{"site-month", month, s.limits.siteMonth},
	} {
		if size > cap.limit {
			return false, nil
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO usage(scope,period,bytes) VALUES(?,?,?)
			ON CONFLICT(scope,period) DO UPDATE SET bytes=usage.bytes+excluded.bytes
			WHERE usage.bytes<=?`, cap.scope, cap.period, size, cap.limit-size)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return false, err
		}
	}
	return true, tx.Commit()
}

func (s *downloadServer) copy(ctx context.Context, w io.Writer, in io.Reader, size int64) error {
	start := time.Now()
	var sent int64
	for sent < size {
		n, err := io.CopyN(w, in, min(64<<10, size-sent))
		if err != nil {
			return err
		}
		sent += n
		when := time.Duration(float64(sent) / float64(s.rate) * float64(time.Second))
		if delay := when - time.Since(start); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil
}
