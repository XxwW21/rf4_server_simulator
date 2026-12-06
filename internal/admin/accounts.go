package admin

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/accountauth"
)

// 账号管理：创建/列表/重置密码/启停。用户名与密码规则在此收口，
// Portal 登录侧不再重复校验（只比对哈希）。

const accountPasswordMinLen = 8

// accountView 是账号的管理后台视图，绝不带 password_hash 出参。
type accountView struct {
	ID        int64  `json:"id"`
	Userid    int64  `json:"userid"`
	Username  string `json:"username"`
	Status    string `json:"status"`
	CreatedTS int64  `json:"createdTs"`
}

func (s *Server) handleAccountList(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.db.ListAccounts(r.Context())
	if err != nil {
		httpError(w, 500, "账号列表读取失败")
		return
	}
	out := make([]accountView, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, accountView{ID: a.ID, Userid: a.Userid, Username: a.Username,
			Status: a.Status, CreatedTS: a.CreatedTS})
	}
	writeJSON(w, map[string]any{"accounts": out})
}

func (s *Server) handleAccountCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	if !accountauth.ValidUsername(req.Username) {
		httpError(w, 400, "用户名需为 3-32 位字母、数字、下划线、点或短横线")
		return
	}
	if len(req.Password) < accountPasswordMinLen {
		httpError(w, 400, "密码至少 8 位")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		httpError(w, 500, "密码加密失败")
		return
	}
	gameHash, err := accountauth.HashGamePassword(req.Password)
	if err != nil {
		httpError(w, 500, "密码加密失败")
		return
	}
	acc, err := s.db.CreateAccountWithGameCredential(r.Context(), req.Username, string(hash), gameHash)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			httpError(w, 409, "用户名已存在")
			return
		}
		httpError(w, 500, "创建账号失败")
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied() // 账号已落库
	aw.audit("account_create", acc.Username, "")
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true, "id": acc.ID, "userid": acc.Userid})
}

func (s *Server) handleRegistrationCodeCreate(w http.ResponseWriter, r *http.Request) {
	code, err := s.db.CreateRegistrationCode(r.Context(), adminOf(r))
	if err != nil {
		s.log.l.Error("生成注册码失败", "err", err)
		httpError(w, http.StatusInternalServerError, "生成注册码失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]string{"code": code})
}

func (s *Server) handleAccountPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       int64  `json:"id"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil || req.ID <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	if len(req.Password) < accountPasswordMinLen {
		httpError(w, 400, "密码至少 8 位")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		httpError(w, 500, "密码加密失败")
		return
	}
	gameHash, err := accountauth.HashGamePassword(req.Password)
	if err != nil {
		httpError(w, 500, "密码加密失败")
		return
	}
	if err := s.db.SetAccountPasswordHashes(r.Context(), req.ID, string(hash), gameHash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpError(w, 404, "账号不存在")
			return
		}
		httpError(w, 500, "重置密码失败")
		return
	}
	target := ""
	if acc, err := s.db.AccountByID(r.Context(), req.ID); err == nil {
		target = acc.Username
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("account_password", target, "")
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAccountStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := readJSON(r, &req); err != nil || req.ID <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	if err := s.db.SetAccountStatus(r.Context(), req.ID, req.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpError(w, 404, "账号不存在")
			return
		}
		httpError(w, 400, err.Error())
		return
	}
	target := ""
	if acc, err := s.db.AccountByID(r.Context(), req.ID); err == nil {
		target = acc.Username
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("account_status", target, req.Status)
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
