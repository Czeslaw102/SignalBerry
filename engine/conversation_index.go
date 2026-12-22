package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// All derived rows live in the same database transaction as their sources.
// The tables can be reconstructed from existing history without relinking.
const conversationIndexSchema = `
CREATE TABLE conversation_rebuild(active INTEGER PRIMARY KEY CHECK(active=1));
CREATE TABLE conversation_head (
 owner TEXT NOT NULL, peer TEXT NOT NULL, id INTEGER NOT NULL, at INTEGER NOT NULL,
 preview TEXT NOT NULL, own INTEGER NOT NULL, files INTEGER NOT NULL, version INTEGER NOT NULL, delivery INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(owner,peer));
CREATE UNIQUE INDEX conversation_head_id ON conversation_head(id);
CREATE TABLE conversation_last_call(owner TEXT NOT NULL, peer TEXT NOT NULL, id INTEGER NOT NULL,
 PRIMARY KEY(owner,peer));
CREATE TABLE conversation_unread(message INTEGER PRIMARY KEY,owner TEXT NOT NULL,peer TEXT NOT NULL,
 sender TEXT NOT NULL,version INTEGER NOT NULL);
CREATE INDEX conversation_unread_version ON conversation_unread(owner,sender,version);
CREATE INDEX conversation_unread_peer ON conversation_unread(owner,peer,message);
CREATE TABLE conversation_badge(owner TEXT NOT NULL,peer TEXT NOT NULL,total INTEGER NOT NULL,
 PRIMARY KEY(owner,peer));
CREATE INDEX message_by_stamp ON message(owner,sent,peer);
CREATE INDEX edit_by_stamp ON message_edit(sent,message);
CREATE VIEW conversation_preview_source AS
 SELECT m.owner,m.peer,m.id,m.timeline_at AS at,substr(m.body,1,160) AS preview,m.sender=m.owner AS own,
 EXISTS(SELECT 1 FROM attachment f WHERE f.message=m.id) AS files,
 coalesce((SELECT max(sent) FROM message_edit WHERE message=m.id),m.sent) AS version FROM live_message m;
CREATE VIEW conversation_delivery_source AS SELECT h.id,
 CASE WHEN NOT h.own THEN 0 WHEN substr(h.peer,1,6)='group:' THEN coalesce(` + groupDeliverySQL + `,1)
 ELSE coalesce(o.stage,1) END AS stage FROM conversation_head h JOIN message m ON m.id=h.id
 LEFT JOIN signalmeow_recipients p ON h.own AND p.account_id=h.owner
 AND substr(h.peer,1,4)='PNI:' AND p.pni_uuid=substr(h.peer,5)
 LEFT JOIN outgoing_receipt o ON h.own AND o.owner=h.owner AND o.recipient=coalesce(p.aci_uuid,h.peer) AND o.sent=h.version;
CREATE VIEW conversation_unread_source AS
 SELECT m.id AS message,m.owner,m.peer,m.sender,
 coalesce((SELECT max(sent) FROM message_edit WHERE message=m.id),m.sent) AS version
 FROM live_message m WHERE m.sender<>m.owner AND NOT EXISTS
 (SELECT 1 FROM incoming_read r WHERE r.owner=m.owner AND r.sender=m.sender
 AND r.sent=coalesce((SELECT max(sent) FROM message_edit WHERE message=m.id),m.sent));
CREATE TRIGGER delivery_on_head_insert AFTER INSERT ON conversation_head WHEN NEW.own AND NOT EXISTS(SELECT 1 FROM conversation_rebuild) BEGIN
 UPDATE conversation_head SET delivery=(SELECT stage FROM conversation_delivery_source WHERE id=NEW.id) WHERE id=NEW.id;
END;
CREATE TRIGGER delivery_on_head_update AFTER UPDATE OF id,own,version ON conversation_head
 WHEN (NEW.id<>OLD.id OR NEW.version<>OLD.version OR NEW.own<>OLD.own) AND NOT EXISTS(SELECT 1 FROM conversation_rebuild) BEGIN
 UPDATE conversation_head SET delivery=(SELECT stage FROM conversation_delivery_source WHERE id=NEW.id) WHERE id=NEW.id;
END;
CREATE TRIGGER badge_insert AFTER INSERT ON conversation_unread WHEN NOT EXISTS(SELECT 1 FROM conversation_rebuild) BEGIN
 INSERT INTO conversation_badge VALUES(NEW.owner,NEW.peer,1)
 ON CONFLICT(owner,peer) DO UPDATE SET total=total+1;
END;
CREATE TRIGGER badge_delete AFTER DELETE ON conversation_unread WHEN NOT EXISTS(SELECT 1 FROM conversation_rebuild) BEGIN
 UPDATE conversation_badge SET total=total-1 WHERE owner=OLD.owner AND peer=OLD.peer;
 DELETE FROM conversation_badge WHERE owner=OLD.owner AND peer=OLD.peer AND total=0;
END;
CREATE TRIGGER unread_read AFTER INSERT ON incoming_read WHEN NOT EXISTS(SELECT 1 FROM conversation_rebuild) BEGIN
 DELETE FROM conversation_unread WHERE owner=NEW.owner AND sender=NEW.sender AND version=NEW.sent;
END;
CREATE TRIGGER unread_read_removed AFTER DELETE ON incoming_read WHEN NOT EXISTS(SELECT 1 FROM conversation_rebuild) BEGIN
 INSERT INTO conversation_unread SELECT * FROM conversation_unread_source WHERE owner=OLD.owner
 AND sender=OLD.sender AND version=OLD.sent AND message IN
 (SELECT id FROM message WHERE owner=OLD.owner AND sent=OLD.sent UNION ALL SELECT message FROM message_edit WHERE sent=OLD.sent)
 ON CONFLICT(message) DO NOTHING;
END;
`

const updateHead = `INSERT INTO conversation_head(owner,peer,id,at,preview,own,files,version) SELECT * FROM conversation_preview_source WHERE id=ROW_ID
 ON CONFLICT(owner,peer) DO UPDATE SET id=excluded.id,at=excluded.at,preview=excluded.preview,
 own=excluded.own,files=excluded.files,version=excluded.version
 WHERE (excluded.at,excluded.id)>=(conversation_head.at,conversation_head.id);`

const updateUnread = `DELETE FROM conversation_unread WHERE message=ROW_ID;
 INSERT INTO conversation_unread SELECT * FROM conversation_unread_source WHERE message=ROW_ID;`

const replaceHead = `DELETE FROM conversation_head WHERE owner=CHAT_OWNER AND peer=CHAT_PEER;
 INSERT INTO conversation_head(owner,peer,id,at,preview,own,files,version) SELECT * FROM conversation_preview_source WHERE id=(SELECT id FROM live_message
 WHERE owner=CHAT_OWNER AND peer=CHAT_PEER ORDER BY timeline_at DESC,id DESC LIMIT 1);`

func (a *account) installConversationIndex() error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var name string
	err = tx.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='conversation_head'").Scan(&name)
	if err == nil {
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.Exec(conversationIndexSchema); err != nil {
		return err
	}

	// Generate only constant DDL. All runtime values come from SQLite's NEW/OLD rows.
	trigger := func(name, event, body, id, owner, peer string) {
		if err != nil {
			return
		}
		body = strings.NewReplacer("ROW_ID", id, "CHAT_OWNER", owner, "CHAT_PEER", peer).Replace(body)
		_, err = tx.Exec("CREATE TRIGGER " + name + " AFTER " + event + " WHEN NOT EXISTS(SELECT 1 FROM conversation_rebuild) BEGIN " + body + " END")
	}
	trigger("summary_message_insert", "INSERT ON message", updateHead+updateUnread, "NEW.id", "", "")
	trigger("summary_message_update", "UPDATE ON message", replaceHead+updateUnread, "NEW.id", "NEW.owner", "NEW.peer")
	trigger("summary_message_delete", "DELETE ON message", replaceHead+"DELETE FROM conversation_unread WHERE message=OLD.id;", "", "OLD.owner", "OLD.peer")
	for _, op := range []struct{ event, row string }{{"INSERT", "NEW"}, {"DELETE", "OLD"}, {"UPDATE", "NEW"}} {
		row := op.row
		key := "(SELECT id FROM message WHERE owner=" + row + ".owner AND peer=" + row + ".peer AND sender=" + row + ".sender AND sent=" + row + ".sent)"
		const refreshDelivery = "UPDATE conversation_head SET delivery=(SELECT stage FROM conversation_delivery_source v WHERE v.id=conversation_head.id) WHERE own AND "
		trigger("summary_receipt_"+op.event, op.event+" ON outgoing_receipt", refreshDelivery+
			"id IN (SELECT id FROM message WHERE owner="+row+".owner AND sent="+row+".sent UNION ALL SELECT message FROM message_edit WHERE sent="+row+".sent) AND owner="+row+".owner;", "", "", "")
		for _, table := range []string{"group_message_recipient", "signalberry_group_member"} {
			trigger("summary_delivery_"+table+"_"+op.event, op.event+" ON "+table, refreshDelivery+"owner=CHAT_OWNER AND peer=CHAT_PEER;", "", row+".owner", row+".peer")
		}
		event := op.event
		mapping := refreshDelivery + "owner=" + row + ".account_id AND peer='PNI:'||" + row + ".pni_uuid;"
		if event == "UPDATE" {
			event = "UPDATE OF aci_uuid,pni_uuid"
			mapping += refreshDelivery + "owner=OLD.account_id AND peer='PNI:'||OLD.pni_uuid;"
		}
		trigger("summary_delivery_pni_"+op.event, event+" ON signalmeow_recipients", mapping, "", "", "")
		trigger("summary_hidden_"+op.event, op.event+" ON deleted_message", replaceHead+updateUnread, key, row+".owner", row+".peer")
		trigger("summary_edit_"+op.event, op.event+" ON message_edit", updateHead+updateUnread, row+".message", "", "")
		trigger("summary_file_"+op.event, op.event+" ON attachment", updateHead, row+".message", "", "")
		trigger("summary_call_"+op.event, op.event+" ON call_history",
			`DELETE FROM conversation_last_call WHERE owner=CHAT_OWNER AND peer=CHAT_PEER;
			INSERT INTO conversation_last_call SELECT owner,peer,id FROM call_history
			WHERE owner=CHAT_OWNER AND peer=CHAT_PEER ORDER BY sent DESC,id DESC LIMIT 1;`, "", row+".owner", row+".peer")
	}
	if err != nil {
		return err
	}
	if err = beginConversationRebuild(a.ctx, tx); err != nil {
		return err
	}
	if err = finishConversationRebuild(a.ctx, tx, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// An import owns the SQLite write transaction. Readers still see the previous
// committed summaries, and rollback restores both the source and the index.
func beginConversationRebuild(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO conversation_rebuild VALUES(1)")
	return err
}

func finishConversationRebuild(ctx context.Context, tx *sql.Tx, owner string) error {
	scope := ""
	var args []any
	if owner != "" {
		scope = " WHERE owner=?1"
		args = []any{owner}
	}
	var statements []string
	for _, tbl := range []string{"conversation_head", "conversation_last_call", "conversation_unread", "conversation_badge"} {
		statements = append(statements, "DELETE FROM "+tbl+scope)
	}
	statements = append(statements,
		`INSERT INTO conversation_head(owner,peer,id,at,preview,own,files,version)
		SELECT v.* FROM (SELECT DISTINCT owner,peer FROM message`+scope+`) p
		CROSS JOIN conversation_preview_source v ON v.id=(SELECT id FROM live_message
		WHERE owner=p.owner AND peer=p.peer ORDER BY timeline_at DESC,id DESC LIMIT 1)`,
		`UPDATE conversation_head SET delivery=(SELECT stage FROM conversation_delivery_source v WHERE v.id=conversation_head.id)`+scope,
		`INSERT INTO conversation_last_call SELECT owner,peer,(SELECT id FROM call_history
		WHERE owner=p.owner AND peer=p.peer ORDER BY sent DESC,id DESC LIMIT 1)
		FROM (SELECT DISTINCT owner,peer FROM call_history`+scope+`) p`,
		"INSERT INTO conversation_unread SELECT * FROM conversation_unread_source"+scope,
		"INSERT INTO conversation_badge SELECT owner,peer,count(*) FROM conversation_unread"+scope+" GROUP BY owner,peer")
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM conversation_rebuild")
	return err
}
