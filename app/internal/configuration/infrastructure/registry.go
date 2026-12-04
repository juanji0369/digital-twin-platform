package infrastructure

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/domain"
)

func (r *Repository) Registrations(ctx context.Context) ([]domain.Registration, error) {
	// 启动时恢复已登记网关的接入身份。
	rows, err := r.db.QueryContext(ctx, "SELECT id,name,token_digest FROM gateways WHERE token_digest IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []domain.Registration
	for rows.Next() {
		var item domain.Registration
		var digest []byte
		if err := rows.Scan(&item.ID, &item.Name, &digest); err != nil {
			return nil, err
		}
		if len(digest) != len(item.Digest) {
			return nil, fmt.Errorf("网关 %q 的凭据摘要长度非法", item.ID)
		}
		copy(item.Digest[:], digest)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Repository) Register(ctx context.Context, item domain.Registration) (domain.View, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.View{}, err
	}
	defer tx.Rollback()
	// 登记信息与凭据摘要同时写入，重复 ID 返回冲突。
	result, err := tx.ExecContext(ctx, `INSERT INTO gateways(id,name,token_digest) VALUES($1,$2,$3)
	ON CONFLICT(id) DO NOTHING`, item.ID, item.Name, item.Digest[:])
	if err != nil {
		return domain.View{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return domain.View{}, err
	}
	if n == 0 {
		return domain.View{}, domain.ErrGatewayExists
	}
	view, _, err := current(ctx, tx, item.ID)
	if err != nil {
		return domain.View{}, err
	}
	return view, tx.Commit()
}

func (r *Repository) UpdateRegistration(ctx context.Context, id, name string, digest *[sha256.Size]byte) error {
	var token []byte
	if digest != nil {
		token = digest[:]
	}
	// 省略的名称或凭据摘要沿用现值，换发凭据时因此可以只更新摘要。
	result, err := r.db.ExecContext(ctx, "UPDATE gateways SET name=COALESCE(NULLIF($1,''),name),token_digest=COALESCE($2,token_digest) WHERE id=$3 AND token_digest IS NOT NULL", name, token, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return domain.ErrGatewayNotFound
	}
	return err
}

func (r *Repository) DeleteRegistration(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err = tx.ExecContext(ctx, "SELECT id FROM gateways WHERE id=$1 FOR UPDATE", id); err != nil {
		return err
	}
	// 与草稿写入和发布使用同一网关行锁，按外键顺序删除配置。
	for _, query := range []string{
		"DELETE FROM communications WHERE device_id IN (SELECT id FROM devices WHERE gateway_id=$1)",
		"DELETE FROM devices WHERE gateway_id=$1",
		"DELETE FROM gateway_drafts WHERE gateway_id=$1",
	} {
		if _, err := tx.ExecContext(ctx, query, id); err != nil {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM gateways WHERE id=$1 AND token_digest IS NOT NULL", id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return domain.ErrGatewayNotFound
	}
	return tx.Commit()
}
