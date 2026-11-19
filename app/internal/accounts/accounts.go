package accounts

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"

	"github.com/yuzhiyi520/digital-twin-platform/internal/sqlite"
)

const presetUsername = "operator"
const passwordRounds = 600000

type Store struct {
	db *sql.DB
}

func Open(ctx context.Context, path, initialPassword string) (*Store, error) {
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	store := &Store{db: db}
	if err = store.seed(ctx, initialPassword); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) seed(ctx context.Context, password string) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS accounts (
 username TEXT PRIMARY KEY NOT NULL, salt BLOB NOT NULL, password_hash BLOB NOT NULL, iterations INTEGER NOT NULL
)`); err != nil {
		return err
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE username=?)", presetUsername).Scan(&exists); err != nil || exists {
		return err
	}
	if len(password) < 12 || len(password) > 1024 {
		return fmt.Errorf("首次启动请通过 APP_PRESET_PASSWORD 为预设账号 %s 设置 12 至 1024 字节的密码", presetUsername)
	}

	// 初始化采用随机盐。重复启动和并发初始化都保留已写入的凭据。
	var salt [16]byte
	rand.Read(salt[:])
	hash, err := pbkdf2.Key(sha256.New, password, salt[:], passwordRounds, sha256.Size)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO accounts (username,salt,password_hash,iterations) VALUES(?,?,?,?)
 ON CONFLICT(username) DO NOTHING`, presetUsername, salt[:], hash, passwordRounds)
	return err
}

func (s *Store) Authenticate(ctx context.Context, username, password string) (bool, error) {
	var salt, hash []byte
	var rounds int
	err := s.db.QueryRowContext(ctx, "SELECT salt,password_hash,iterations FROM accounts WHERE username=?", username).
		Scan(&salt, &hash, &rounds)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	computed, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(computed, hash) == 1, nil
}
