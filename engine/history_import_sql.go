package main

import (
	"context"
	"database/sql"
	"errors"
)

// Import statements live on the transaction that owns their row IDs and
// temporary tables. database/sql closes them on commit or rollback.
type historyImportSQL struct {
	ctx   context.Context
	tx    *sql.Tx
	stmts map[string]*sql.Stmt
}

func newHistoryImportSQL(ctx context.Context, tx *sql.Tx) *historyImportSQL {
	return &historyImportSQL{ctx: ctx, tx: tx, stmts: make(map[string]*sql.Stmt)}
}

func (q *historyImportSQL) prepare(query string) (*sql.Stmt, error) {
	if stmt := q.stmts[query]; stmt != nil {
		return stmt, nil
	}
	stmt, err := q.tx.PrepareContext(q.ctx, query)
	if err == nil {
		q.stmts[query] = stmt
	}
	return stmt, err
}

func (q *historyImportSQL) execute(query string, args ...any) (sql.Result, error) {
	stmt, err := q.prepare(query)
	if err != nil {
		return nil, err
	}
	return stmt.ExecContext(q.ctx, args...)
}

func (q *historyImportSQL) exec(query string, args ...any) error {
	_, err := q.execute(query, args...)
	return err
}

func (q *historyImportSQL) lookupID(query string, args ...any) (int64, error) {
	stmt, err := q.prepare(query)
	if err != nil {
		return 0, err
	}
	var id int64
	err = stmt.QueryRowContext(q.ctx, args...).Scan(&id)
	return id, err
}

func (q *historyImportSQL) messageID(owner, peer, sender, sent, body, received, timeline any) (int64, error) {
	res, err := q.execute(`INSERT INTO message(owner,peer,sender,sent,body,received,timeline_at)
		SELECT ?1,?2,?3,?4,?5,?6,?7 WHERE NOT EXISTS(
		SELECT 1 FROM deleted_message WHERE owner=?1 AND peer=?2 AND sender=?3 AND sent=?4)
		ON CONFLICT(owner,peer,sender,sent) DO NOTHING`, owner, peer, sender, sent, body, received, timeline)
	if err != nil {
		return 0, err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if inserted == 1 {
		return res.LastInsertId()
	}
	id, err := q.lookupID("SELECT id FROM live_message WHERE owner=? AND peer=? AND sender=? AND sent=?", owner, peer, sender, sent)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil // Deleted locally. Its attachments and edits must also stay deleted.
	}
	return id, err
}
