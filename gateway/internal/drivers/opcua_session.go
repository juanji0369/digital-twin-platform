package drivers

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"strings"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

func (d *opcuaDriver) connect() (client *opcua.Client, err error) {
	o := d.options
	ctx, cancel := context.WithTimeout(d.ctx, ms(o.Timeout))
	defer cancel()
	mode := ua.MessageSecurityModeNone
	switch strings.ToLower(o.SecurityMode) {
	case "sign":
		mode = ua.MessageSecurityModeSign
	case "signandencrypt":
		mode = ua.MessageSecurityModeSignAndEncrypt
	}
	policy := o.SecurityPolicy
	if policy == "" {
		policy = ua.SecurityPolicyURINone
	}
	// 先向服务器获取端点清单。连接选项需要与服务端支持的安全策略和认证方式匹配。
	endpoints, err := opcua.GetEndpoints(ctx, o.Endpoint, opcua.DialTimeout(ms(o.Timeout)), opcua.RequestTimeout(ms(o.Timeout)))
	if err != nil {
		return nil, err
	}
	token := ua.UserTokenTypeAnonymous
	opts := []opcua.Option{opcua.AutoReconnect(true), opcua.DialTimeout(ms(o.Timeout)), opcua.RequestTimeout(ms(o.Timeout)),
		opcua.SessionTimeout(ms(o.SessionTimeout)), opcua.StateChangedFunc(func(state opcua.ConnState) {
			if d.ctx.Err() != nil {
				return
			}
			// 连接状态变化时更新运行状态，同时唤醒订阅管理循环重新检查。
			switch state {
			case opcua.Connected:
				d.cb.State("OK")
				d.signal()
			case opcua.Disconnected, opcua.Reconnecting, opcua.Closed:
				d.cb.State("CONNECTION_ERROR")
				d.signal()
			}
		})}
	// 会话用户认证支持用户名密码、证书或匿名。它和下面用于保护通道的证书配置各有用途。
	switch o.Auth.Type {
	case "username":
		token = ua.UserTokenTypeUserName
		opts = append(opts, opcua.AuthUsername(o.Auth.Username, o.Auth.Password))
	case "certificate":
		token = ua.UserTokenTypeCertificate
		cert, err := readCertificate(o.Auth.Certificate)
		if err != nil {
			return nil, err
		}
		key, err := readRSAKey(o.Auth.Key)
		if err != nil {
			return nil, err
		}
		opts = append(opts, opcua.AuthCertificate(cert), opcua.AuthPrivateKey(key))
	default:
		opts = append(opts, opcua.AuthAnonymous())
	}
	ep, err := opcua.SelectEndpoint(endpointsForIdentity(endpoints, token), policy, mode)
	if err != nil {
		return nil, err
	}
	if mode != ua.MessageSecurityModeNone {
		cert, err := readCertificate(o.Certificate)
		if err != nil {
			return nil, err
		}
		key, err := readRSAKey(o.Key)
		if err != nil {
			return nil, err
		}
		// 配置服务端证书时，按证书内容校验端点公布的证书。
		if o.TLS.CA != "" {
			server, err := readCertificate(o.TLS.CA)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(server, ep.ServerCertificate) {
				return nil, fmt.Errorf("OPC UA 服务端证书不匹配")
			}
		}
		opts = append(opts, opcua.Certificate(cert), opcua.PrivateKey(key))
	}
	// 把选中端点的参数放入客户端配置，实际连接失败时清理已创建的客户端。
	opts = append(opts, opcua.SecurityFromEndpoint(ep, token))
	client, err = opcua.NewClient(o.Endpoint, opts...)
	if err != nil {
		return nil, err
	}
	if err = client.Connect(ctx); err != nil {
		d.closeClient(client)
		return nil, err
	}
	return client, nil
}

// 保留服务端返回的顺序，供 SelectEndpoint 按安全模式和策略选择。
func endpointsForIdentity(endpoints []*ua.EndpointDescription, token ua.UserTokenType) []*ua.EndpointDescription {
	eligible := make([]*ua.EndpointDescription, 0, len(endpoints))
	for _, endpoint := range endpoints {
		for _, identity := range endpoint.UserIdentityTokens {
			if identity.TokenType == token {
				eligible = append(eligible, endpoint)
				break
			}
		}
	}
	return eligible
}

func readCertificate(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// 兼容 PEM 和已是二进制 DER 的证书文件，统一解析校验后把 DER 字节交给库。
	if b, _ := pem.Decode(raw); b != nil {
		raw = b.Bytes
	}
	if _, err = x509.ParseCertificate(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func readRSAKey(path string) (*rsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if b, _ := pem.Decode(raw); b != nil {
		raw = b.Bytes
	}
	// 先尝试 RSA 专用的 PKCS#1 格式，再尝试通用的 PKCS#8 并确认密钥类型为 RSA。
	if k, err := x509.ParsePKCS1PrivateKey(raw); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return nil, err
	}
	if key, ok := k.(*rsa.PrivateKey); ok {
		return key, nil
	}
	return nil, fmt.Errorf("OPC UA 需要 RSA 私钥")
}

func (d *opcuaDriver) closeClient(client *opcua.Client) {
	// 关闭会话使用独立超时，设备上下文已取消时仍能发出关闭请求。
	ctx, cancel := context.WithTimeout(context.Background(), ms(d.options.Timeout))
	defer cancel()
	_ = client.Close(ctx)
}
