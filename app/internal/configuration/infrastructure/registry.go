package infrastructure

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
)

func (r *Repository) Registrations(ctx context.Context) ([]domain.Registration, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT gateway_id,name,token_digest FROM gateway_registry ORDER BY gateway_id")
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

// Register 将网关的空配置和接入凭据一并提交，避免留下无法接入的网关。
func (r *Repository) Register(ctx context.Context, item domain.Registration) (domain.View, error) {
	r.write.Lock()
	defer r.write.Unlock()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.View{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO gateways(id) VALUES(?)", item.ID); err != nil {
		return domain.View{}, err
	}
	result, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO gateway_registry VALUES(?,?,?)", item.ID, item.Name, item.Digest[:])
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
	result, err := r.db.ExecContext(ctx, "UPDATE gateway_registry SET name=COALESCE(NULLIF(?,''),name),token_digest=COALESCE(?,token_digest) WHERE gateway_id=?", name, token, id)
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

	result, err := tx.ExecContext(ctx, "DELETE FROM gateway_registry WHERE gateway_id=?", id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrGatewayNotFound
	}
	// 按外键依赖顺序删除 App 配置。业务事件和 Gateway 本地数据由各自的存储保留。
	for _, query := range []string{
		"DELETE FROM properties WHERE device_id IN (SELECT id FROM devices WHERE gateway_id=?)",
		"DELETE FROM communications WHERE device_id IN (SELECT id FROM devices WHERE gateway_id=?)",
		"DELETE FROM devices WHERE gateway_id=?",
		"DELETE FROM gateway_drafts WHERE gateway_id=?",
		"DELETE FROM gateways WHERE id=?",
	} {
		if _, err := tx.ExecContext(ctx, query, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
