package portal

import (
	"errors"
	"html/template"
	"mime"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/accountauth"
	"rf4server/internal/store"
)

var registrationPage = template.Must(template.ParseFS(assets, "registration.gohtml"))

type registrationView struct {
	Username string
	UID      int64
	Error    string
	Field    string
}

func renderRegistration(w http.ResponseWriter, status int, view registrationView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_ = registrationPage.ExecuteTemplate(w, "registration.gohtml", view)
}

func (s *Server) showRegistration(w http.ResponseWriter, _ *http.Request) {
	renderRegistration(w, http.StatusOK, registrationView{})
}

func (s *Server) registerAccount(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
		renderRegistration(w, http.StatusBadRequest, registrationView{Error: "无法读取表单，请重新填写。"})
		return
	}

	username := strings.TrimSpace(r.PostForm.Get("username"))
	password := r.PostForm.Get("password")
	code := strings.TrimSpace(r.PostForm.Get("code"))
	showError := func(status int, field, message string) {
		renderRegistration(w, status, registrationView{Username: username, Field: field, Error: message})
	}

	switch {
	case !accountauth.ValidUsername(username):
		showError(http.StatusBadRequest, "username", "用户名需为 3–32 位字母、数字、下划线、点或短横线。")
		return
	case len(password) < 8 || len(password) > 72:
		showError(http.StatusBadRequest, "password", "密码需为 8–72 字节。")
		return
	case len(code) != 26:
		showError(http.StatusBadRequest, "code", "注册码无效或已使用。")
		return
	}

	ctx := r.Context()
	available, err := s.db.RegistrationCodeAvailable(ctx, code)
	if err != nil {
		showError(http.StatusInternalServerError, "", "暂时无法注册，请稍后重试。")
		return
	}
	if !available {
		showError(http.StatusBadRequest, "code", "注册码无效或已使用。")
		return
	}

	select {
	case s.registrations <- struct{}{}:
		defer func() { <-s.registrations }()
	default:
		showError(http.StatusServiceUnavailable, "", "注册较忙，请稍后重试。")
		return
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		showError(http.StatusInternalServerError, "", "暂时无法注册，请稍后重试。")
		return
	}
	gameHash, err := accountauth.HashGamePassword(password)
	if err != nil {
		showError(http.StatusInternalServerError, "", "暂时无法注册，请稍后重试。")
		return
	}

	uid, err := s.db.RegisterAccount(ctx, code, username, string(passwordHash), gameHash)
	switch {
	case err == nil:
		renderRegistration(w, http.StatusCreated, registrationView{Username: username, UID: uid})
	case errors.Is(err, store.ErrUsernameTaken):
		showError(http.StatusConflict, "username", "用户名已存在，请换一个。")
	case errors.Is(err, store.ErrRegistrationCode):
		showError(http.StatusBadRequest, "code", "注册码无效或已使用。")
	default:
		showError(http.StatusInternalServerError, "", "暂时无法注册，请稍后重试。")
	}
}
