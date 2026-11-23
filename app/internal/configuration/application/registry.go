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
	ID         string
	Name       string
	InstanceID string
}

func (s *Service) Gateways(ctx context.Context) ([]Gateway, error) {
	// 列表读取等待登记同步至运行视图后再读取持久化的网关集合。
	s.writes.Lock()
	defer s.writes.Unlock()
	items, err := s.repo.Registrations(ctx)
	if err != nil {
		return nil, err
	}
	gateways := make([]Gateway, 0, len(items))
	for _, item := range items {
		gateways = append(gateways, Gateway{ID: item.ID, Name: item.Name, InstanceID: s.runtime.InstanceID(item.ID)})
	}
	return gateways, nil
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

func (s *Service) CreateGateway(ctx context.Context, id, name, actor string) (Gateway, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = id
	}
	if !gatewayIDPattern.MatchString(id) || !validName(name) {
		return Gateway{}, "", fmt.Errorf("%w：网关 ID 须为 1 至 64 个字母、数字、下划线或连字符，且以字母或数字开头。名称须为 1 至 100 字", domain.ErrInvalidGateway)
	}
	token, digest := gatewayToken()
	s.writes.Lock()
	view, err := s.repo.Register(ctx, domain.Registration{ID: id, Name: name, Digest: digest})
	if err == nil {
		s.runtime.Register(id, view, digest)
	}
	s.writes.Unlock()
	if err != nil {
		return Gateway{}, "", err
	}
	s.audit(ctx, id, "gateway.created", actor, view.Version, nil)
	return Gateway{ID: id, Name: name}, token, nil
}

// checkInstance 与后续登记写入共用应用服务的写锁，防止旧窗口操作同 ID 的新网关。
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

func (s *Service) RenameGateway(ctx context.Context, id, name, actor, expected string) (Gateway, error) {
	name = strings.TrimSpace(name)
	if !validName(name) {
		return Gateway{}, fmt.Errorf("%w：网关名称须为 1 至 100 字", domain.ErrInvalidGateway)
	}
	s.writes.Lock()
	if err := s.checkInstance(id, expected); err != nil {
		s.writes.Unlock()
		return Gateway{}, err
	}
	err := s.repo.UpdateRegistration(ctx, id, name, nil)
	version := s.runtime.Version(id)
	s.writes.Unlock()
	if err != nil {
		return Gateway{}, err
	}
	s.audit(ctx, id, "gateway.renamed", actor, version, nil)
	return Gateway{ID: id, Name: name}, nil
}

func (s *Service) RotateGateway(ctx context.Context, id, actor, expected string) (string, error) {
	token, digest := gatewayToken()
	s.writes.Lock()
	if err := s.checkInstance(id, expected); err != nil {
		s.writes.Unlock()
		return "", err
	}
	err := s.repo.UpdateRegistration(ctx, id, "", &digest)
	version := s.runtime.Version(id)
	if err == nil {
		s.runtime.Rotate(id, digest)
	}
	s.writes.Unlock()
	if err != nil {
		return "", err
	}
	s.audit(ctx, id, "gateway.token.rotated", actor, version, nil)
	return token, nil
}

func (s *Service) DeleteGateway(ctx context.Context, id, actor, expected string) error {
	s.writes.Lock()
	if err := s.checkInstance(id, expected); err != nil {
		s.writes.Unlock()
		return err
	}
	version := s.runtime.Version(id)
	err := s.repo.DeleteRegistration(ctx, id)
	if err == nil {
		s.runtime.Remove(id)
	}
	s.writes.Unlock()
	if err == nil {
		s.audit(ctx, id, "gateway.deleted", actor, version, nil)
	}
	return err
}
