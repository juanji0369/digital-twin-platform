package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
)

var gatewayIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
var ErrGatewayReplaced = errors.New("网关已重新登记，请刷新列表后再操作")

type Gateway struct {
	ID    string
	Name  string
	Token string
}

func gatewayToken() (string, [sha256.Size]byte) {
	var raw [32]byte
	rand.Read(raw[:])
	token := hex.EncodeToString(raw[:])
	return token, sha256.Sum256([]byte(token))
}

func validName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 100
}

func (s *Service) CreateGateway(ctx context.Context, id, name string) (Gateway, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = id
	}
	if !gatewayIDPattern.MatchString(id) || !validName(name) {
		return Gateway{}, fmt.Errorf("%w：网关 ID 须为 1 至 64 个字母、数字、下划线或连字符，且以字母或数字开头。名称须为 1 至 100 字", domain.ErrInvalidGateway)
	}
	return submit(ctx, s, id, "CreateGateway", func() (Gateway, error) {
		token, digest := gatewayToken()
		view, err := s.repo.Register(ctx, domain.Registration{ID: id, Name: name, Digest: digest})
		if err != nil {
			return Gateway{}, err
		}
		s.runtime.Register(id, view, digest)
		s.audit("gateway.create", id, map[string]string{"name": name})
		return Gateway{ID: id, Name: name, Token: token}, nil
	})
}

// 检查和写入在同一请求内串行执行，防止旧窗口操作同 ID 的新网关。
func (s *Service) checkInstance(id, expected string) error {
	if expected == "" {
		return nil
	}
	current := s.runtime.InstanceID(id)
	if current == "" {
		return domain.ErrGatewayNotFound
	}
	if current != expected {
		return ErrGatewayReplaced
	}
	return nil
}

func (s *Service) RotateGateway(ctx context.Context, id, expected string) (string, error) {
	return submit(ctx, s, id, "RotateGateway", func() (string, error) {
		token, digest := gatewayToken()
		if err := s.checkInstance(id, expected); err != nil {
			return "", err
		}
		err := s.repo.UpdateRegistration(ctx, id, "", &digest)
		if err != nil {
			return "", err
		}
		s.runtime.Rotate(id, digest)
		s.audit("gateway.rotateToken", id, struct{}{})
		return token, nil
	})
}

func (s *Service) DeleteGateway(ctx context.Context, id, expected string) error {
	_, err := submit(ctx, s, id, "DeleteGateway", func() (struct{}, error) {
		if err := s.checkInstance(id, expected); err != nil {
			return struct{}{}, err
		}
		err := s.repo.DeleteRegistration(ctx, id)
		if err == nil {
			s.runtime.Remove(id)
			s.audit("gateway.delete", id, struct{}{})
		}
		return struct{}{}, err
	})
	return err
}
