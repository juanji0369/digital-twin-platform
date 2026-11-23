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
	if _, err := bcrypt.Cost([]byte(hash)); err != nil {
		return nil, fmt.Errorf("APP_ADMIN_PASSWORD_HASH 需要 bcrypt 哈希: %w", err)
	}
	if len(key) < 32 {
		return nil, errors.New("APP_JWT_SECRET 至少需要 32 字节")
	}
	return &Store{username, []byte(hash), []byte(key)}, nil
}

func (s *Store) Login(username, password string) (string, time.Time, error) {
	if bcrypt.CompareHashAndPassword(s.hash, []byte(password)) != nil || subtle.ConstantTimeCompare([]byte(username), []byte(s.username)) != 1 {
		return "", time.Time{}, nil
	}
	expires := time.Now().Add(8 * time.Hour).Truncate(time.Second)
	claims := jwt.RegisteredClaims{Subject: s.username, ExpiresAt: jwt.NewNumericDate(expires)}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
	return token, expires, err
}

func (s *Store) Verify(token string) (string, time.Time, bool) {
	claims := new(jwt.RegisteredClaims)
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return s.key, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(s.username))
	if err != nil {
		return "", time.Time{}, false
	}
	return claims.Subject, claims.ExpiresAt.Time, true
}
