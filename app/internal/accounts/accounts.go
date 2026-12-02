package accounts

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"time"
)

type Store struct {
	username  string
	hash, key []byte
}

func New(username, hash, key string) (*Store, error) {
	if username == "" {
		return nil, errors.New("缺少 APP_ADMIN_USERNAME")
	}
	// 启动时先确认密码配置是可用的 bcrypt 哈希，避免服务启动后所有登录都失败。
	if _, err := bcrypt.Cost([]byte(hash)); err != nil {
		return nil, fmt.Errorf("APP_ADMIN_PASSWORD_HASH 需要 bcrypt 哈希: %w", err)
	}
	if len(key) < 32 {
		return nil, errors.New("APP_JWT_SECRET 至少需要 32 字节")
	}
	return &Store{username, []byte(hash), []byte(key)}, nil
}

func (s *Store) Login(username, password string) (string, time.Time, error) {
	// 用 bcrypt 校验密码，并比较固定管理员账号。凭据不匹配时交给 HTTP 层返回统一的登录失败提示。
	if bcrypt.CompareHashAndPassword(s.hash, []byte(password)) != nil || subtle.ConstantTimeCompare([]byte(username), []byte(s.username)) != 1 {
		return "", time.Time{}, nil
	}
	// 密码校验通过后，把账号和到期时间写入签名凭证，供后续请求恢复登录身份。
	expires := time.Now().Add(8 * time.Hour).Truncate(time.Second)
	claims := jwt.RegisteredClaims{Subject: s.username, ExpiresAt: jwt.NewNumericDate(expires)}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
	return token, expires, err
}

func (s *Store) Verify(token string) (string, time.Time, bool) {
	claims := new(jwt.RegisteredClaims)
	// 只接受由本服务密钥签发、属于当前管理员且仍在有效期内的凭证。
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return s.key, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(s.username))
	if err != nil {
		return "", time.Time{}, false
	}
	return claims.Subject, claims.ExpiresAt.Time, true
}
