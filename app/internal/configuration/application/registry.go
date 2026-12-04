package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/domain"
)

var gatewayIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type Gateway struct {
	ID    string
	Name  string
	Token string
}

func gatewayToken() (string, [sha256.Size]byte) {
	var raw [32]byte
	rand.Read(raw[:])
	token := hex.EncodeToString(raw[:])
	// 把明文返回给登记或换发凭据的调用方。后续验证网关身份只需保存并比对摘要。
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
		// 登记写库成功后再建立内存视图和接入身份，并返回本次生成的明文凭据。
		s.events.Registered.Publish(domain.GatewayRegistered{ID: id, View: view, Digest: digest})
		s.audit("gateway.create", id, map[string]string{"name": name})
		return Gateway{ID: id, Name: name, Token: token}, nil
	})
}

func (s *Service) RotateGateway(ctx context.Context, id string) (string, error) {
	return submit(ctx, s, id, "RotateGateway", func() (string, error) {
		token, digest := gatewayToken()
		err := s.repo.UpdateRegistration(ctx, id, "", &digest)
		if err != nil {
			return "", err
		}
		// 新凭据提交后刷新内存摘要，并关闭旧凭据已经建立的流。
		s.events.Rotated.Publish(domain.TokenRotated{ID: id, Digest: digest})
		s.audit("gateway.rotateToken", id, struct{}{})
		return token, nil
	})
}

func (s *Service) DeleteGateway(ctx context.Context, id string) error {
	_, err := submit(ctx, s, id, "DeleteGateway", func() (struct{}, error) {
		// 先提交数据库删除，再撤销接入资格并移除内存视图和大屏订阅。
		err := s.repo.DeleteRegistration(ctx, id)
		if err == nil {
			s.events.Deleted.Publish(id)
			s.audit("gateway.delete", id, struct{}{})
		}
		return struct{}{}, err
	})
	return err
}
