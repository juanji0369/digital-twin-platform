package infrastructure

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
)

func (r *Repository) Registrations(ctx context.Context) ([]domain.Registration, error) {
	// 只恢复已经获得接入凭据的网关。缺少凭据的旧记录可以在登记时补齐。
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
	r.write.Lock()
	defer r.write.Unlock()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.View{}, err
	}
	defer tx.Rollback()
	// 将登记信息和凭据摘要写入同一条记录。已有凭据时保留原登记，缺凭据的旧记录允许补登记。
	result, err := tx.ExecContext(ctx, `INSERT INTO gateways(id,name,token_digest) VALUES(?,?,?)
	ON CONFLICT(id) DO UPDATE SET name=excluded.name,token_digest=excluded.token_digest WHERE gateways.token_digest IS NULL`, item.ID, item.Name, item.Digest[:])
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
	r.write.Lock()
	defer r.write.Unlock()
	var token []byte
	if digest != nil {
		token = digest[:]
	}
	// 省略的名称或凭据摘要沿用现值，换发凭据时因此可以只更新摘要。
	result, err := r.db.ExecContext(ctx, "UPDATE gateways SET name=COALESCE(NULLIF(?,''),name),token_digest=COALESCE(?,token_digest) WHERE id=? AND token_digest IS NOT NULL", name, token, id)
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
	r.write.Lock()
	defer r.write.Unlock()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 按外键依赖顺序删除 App 配置。业务事件和 Gateway 本地数据由各自的存储保留。
	for _, query := range []string{
		"DELETE FROM properties WHERE device_id IN (SELECT id FROM devices WHERE gateway_id=?)",
		"DELETE FROM communications WHERE device_id IN (SELECT id FROM devices WHERE gateway_id=?)",
		"DELETE FROM devices WHERE gateway_id=?",
		"DELETE FROM gateway_drafts WHERE gateway_id=?",
	} {
		if _, err := tx.ExecContext(ctx, query, id); err != nil {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM gateways WHERE id=? AND token_digest IS NOT NULL", id)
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
