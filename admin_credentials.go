package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// 管理员账号密码：优先用配置库里的 bcrypt 哈希，没有时回退到安装时生成的 env。
//
// 存在配置库意味着两件事：后台可以改，且忘记密码时可以用命令行重置——
// 不用去翻 secrets.env，也不用为了改密码重装。

const (
	settingAdminUser = "admin_user"
	settingAdminHash = "admin_pass_hash"
	minAdminPassword = 8
)

func (s *proxyServer) adminUsername() string {
	if s.config != nil {
		if value := s.config.setting(settingAdminUser, ""); value != "" {
			return value
		}
	}
	return s.adminUser
}

func (s *proxyServer) verifyAdminPassword(password string) bool {
	if password == "" {
		return false
	}
	if s.config != nil {
		if hash := s.config.setting(settingAdminHash, ""); hash != "" {
			return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
		}
	}
	if s.adminPass == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(password), []byte(s.adminPass)) == 1
}

func (s *proxyServer) setAdminCredentials(user, password string) error {
	user = strings.TrimSpace(user)
	if user == "" {
		return errors.New("账号不能为空")
	}
	if len(password) < minAdminPassword {
		return errors.New("密码至少 8 位")
	}
	if s.config == nil {
		return errors.New("配置库未初始化")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.config.setSetting(settingAdminUser, user); err != nil {
		return err
	}
	return s.config.setSetting(settingAdminHash, string(hash))
}

// handleAdminCredentials 修改后台账号密码；需要先验证当前密码。
func (s *proxyServer) handleAdminCredentials(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var request struct {
		CurrentPassword string `json:"currentPassword"`
		Username        string `json:"username"`
		Password        string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}
	if !s.verifyAdminPassword(request.CurrentPassword) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "当前密码不正确"})
		return
	}

	username := request.Username
	if strings.TrimSpace(username) == "" {
		username = s.adminUsername()
	}
	if err := s.setAdminCredentials(username, request.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// 改完密码让所有后台会话失效，包括当前这个。
	s.adminSessions.dropAll()
	writeAuditTrail("credentials_update", username, "后台账号密码已更新")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"relogin": true,
		"message": "账号密码已更新，请重新登录",
	})
}

// resetAdminPasswordCLI 供 --reset-admin 使用：生成随机密码写入配置库并打印一次。
func resetAdminPasswordCLI(configPath string) error {
	config, err := openConfigStore(configPath)
	if err != nil {
		return err
	}
	defer config.close()

	password := newNodeToken()[:16]
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	user := config.setting(settingAdminUser, "admin")
	if err := config.setSetting(settingAdminUser, user); err != nil {
		return err
	}
	if err := config.setSetting(settingAdminHash, string(hash)); err != nil {
		return err
	}
	config.auditAppend("credentials_reset", "cli", "命令行重置后台密码")

	_, _ = fmt.Printf("配置库：%s\n账号：%s\n新密码：%s\n请立即保存，这个密码只显示一次。\n", configPath, user, password)
	return nil
}
