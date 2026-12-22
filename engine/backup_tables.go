package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const backupContactSchema = `
CREATE TABLE IF NOT EXISTS backup_contact (
 owner TEXT NOT NULL, peer TEXT NOT NULL, name TEXT NOT NULL, phone TEXT NOT NULL,
 PRIMARY KEY(owner,peer));
`

type backupTable struct {
	name, columns string
	blob          int // 1-based position of the BLOB column
}

// Keep Signal's linked-device tables, credentials, and keys out of the archive.
// owner and database-local row IDs are bound separately when restoring.
var backupMessages = backupTable{"message", "id,peer,sender,sent,body,received,timeline_at", 0}
var backupAttachments = backupTable{"attachment", "id,message,name,pointer", 4}

var backupTables = []backupTable{
	backupMessages,
	{"message_edit", "message,sent,body", 0},
	{"message_quote", "message,quote", 2},
	{"group_poll", "message,options,multiple", 2},
	backupAttachments,
	{"call_history", "peer,call_id,sent,inbound,outcome,seconds", 0},
	{"signalberry_group", "peer,title,joined,seen,revision,admin", 0},
	{"signalberry_group_event", "peer,revision,at,events", 4},
	{"signalberry_group_member", "peer,member", 0},
	{"group_message_recipient", "peer,sent,recipient", 0},
	{"group_poll_vote", "peer,author,target,voter,count,stamp,choices", 7},
	{"group_poll_end", "peer,author,target,stamp", 0},
	{"chat_timer", "peer,seconds,version", 0},
	{"message_reaction", "peer,author,target,reactor,stamp,emoji", 0},
	{"message_pin", "peer,author,target,stamp,expiry", 0},
	{"incoming_read", "sender,sent,acknowledged", 0},
	{"outgoing_receipt", "recipient,sent,stage", 0},
	{"outgoing_receipt_time", "recipient,sent,stage,at", 0},
	{"backup_contact", "peer,name,phone", 0},
}

func (t backupTable) selectSQL(full bool) string {
	live := "SELECT id FROM live_message WHERE owner=?1"
	if !full {
		live += " AND (body<>'' OR id IN (SELECT message FROM group_poll))"
	}
	switch t.name {
	case "message":
		return "SELECT " + t.columns + " FROM message WHERE id IN (" + live + ") ORDER BY id"
	case "attachment":
		return "SELECT " + t.columns + " FROM attachment WHERE message IN (" + live + ") ORDER BY message,id"
	case "message_edit", "message_quote", "group_poll":
		return "SELECT " + t.columns + " FROM " + t.name + " WHERE message IN (" + live + ") ORDER BY message"
	case "backup_contact":
		return `SELECT CASE WHEN aci_uuid IS NOT NULL AND aci_uuid<>'' THEN aci_uuid ELSE 'PNI:'||pni_uuid END,
			coalesce(nullif(nickname,''),nullif(contact_name,''),nullif(profile_name,''),nullif(e164_number,''),''),
			coalesce(e164_number,'') FROM signalmeow_recipients WHERE account_id=?1 AND blocked=0 AND
			(coalesce(aci_uuid,'')<>'' OR coalesce(pni_uuid,'')<>'')
			UNION ALL SELECT peer,name,phone FROM backup_contact WHERE owner=?1`
	default:
		return "SELECT " + t.columns + " FROM " + t.name + " WHERE owner=?1"
	}
}

type backupMediaSource struct {
	ID, Message int64
	Name        string
	Pointer     []byte
}

func (a *account) snapshotBackup(ctx context.Context, owner string, full bool, metadata, media io.Writer) (backupResult, error) {
	tx, err := a.snapshots.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return backupResult{}, err
	}
	defer tx.Rollback()
	var result backupResult
	for _, table := range backupTables {
		if table == backupAttachments && !full {
			continue
		}
		if err = writeBackupRows(ctx, tx, owner, table, full, metadata, media, &result); err != nil {
			diagnose(ctx, "backup snapshot table=%s error=%s", table.name, diagnosticError(err))
			return result, err
		}
	}
	return result, tx.Commit()
}

func writeBackupRows(ctx context.Context, tx *sql.Tx, owner string, table backupTable, full bool, metadata, media io.Writer, result *backupResult) error {
	rows, err := tx.QueryContext(ctx, table.selectSQL(full), owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	values := make([]any, strings.Count(table.columns, ",")+1)
	targets := make([]any, len(values))
	for i := range values {
		targets[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return err
		}
		if !full && table.name == "message_quote" {
			var quote signalpb.DataMessage_Quote
			raw, ok := values[1].([]byte)
			if !ok {
				return fmt.Errorf("invalid backup quote BLOB")
			}
			if err := proto.Unmarshal(raw, &quote); err != nil {
				return err
			}
			for _, attachment := range quote.GetAttachments() {
				attachment.Thumbnail = nil
			}
			plain, err := proto.Marshal(&quote)
			if err != nil {
				return err
			}
			values[1] = plain
		}
		if err := writeBackupRecord(metadata, backupRow{Table: table.name, Values: values}); err != nil {
			return err
		}
		switch table.name {
		case "message":
			result.Messages++
		case "call_history":
			result.Calls++
		case "attachment":
			id, hasID := values[0].(int64)
			message, hasMessage := values[1].(int64)
			name, hasName := values[2].(string)
			pointer, hasPointer := values[3].([]byte)
			if !hasID || !hasMessage || !hasName || !hasPointer {
				return fmt.Errorf("invalid backup attachment row")
			}
			item := backupMediaSource{id, message, name, pointer}
			if err := writeBackupRecord(media, item); err != nil {
				return err
			}
			result.Files++
		}
	}
	return rows.Err()
}

type backupRow struct {
	Table  string
	Values []any
}

func (r *backupRow) unmarshal(raw []byte) error {
	var row struct {
		Table  string
		Values []json.RawMessage
	}
	if err := json.Unmarshal(raw, &row); err != nil {
		return errBackupInvalid
	}
	var table backupTable
	for _, t := range backupTables {
		if t.name == row.Table {
			table = t
			break
		}
	}
	if table.name == "" || len(row.Values) != strings.Count(table.columns, ",")+1 {
		return errBackupInvalid
	}
	r.Table = row.Table
	r.Values = make([]any, len(row.Values))
	for i, v := range row.Values {
		var err error
		switch {
		case table.blob == i+1:
			var b []byte
			err = json.Unmarshal(v, &b)
			r.Values[i] = b
		case len(v) > 0 && v[0] == '"':
			var s string
			err = json.Unmarshal(v, &s)
			r.Values[i] = s
		default:
			r.Values[i], err = strconv.ParseInt(string(v), 10, 64)
		}
		if err != nil {
			return errBackupInvalid
		}
	}
	return nil
}

const backupMessageMap = "signalberry_restore_message"

func restoreMessage(q *historyImportSQL, owner string, values []any) error {
	id, err := q.messageID(owner, values[1], values[2], values[3], values[4], values[5], values[6])
	if err != nil || id == 0 {
		return err
	}
	return q.exec("INSERT INTO "+backupMessageMap+" VALUES(?,?)", values[0], id)
}

func restoreOtherBackupRow(q *historyImportSQL, owner string, row backupRow) error {
	for _, table := range backupTables {
		if table.name != row.Table {
			continue
		}
		var query string
		var args []any
		switch row.Table {
		case "message_edit", "message_quote", "group_poll":
			args = append(row.Values[1:], row.Values[0])
			query = "INSERT INTO " + table.name + "(" + table.columns + ") SELECT id," +
				strings.TrimSuffix(strings.Repeat("?,", len(args)-1), ",") + " FROM " + backupMessageMap + " WHERE old=?"
		default:
			args = append([]any{owner}, row.Values...)
			query = "INSERT INTO " + table.name + "(owner," + table.columns + ") VALUES(" +
				strings.TrimSuffix(strings.Repeat("?,", len(args)), ",") + ")"
		}
		switch row.Table {
		case "outgoing_receipt":
			query += " ON CONFLICT(owner,recipient,sent) DO UPDATE SET stage=max(stage,excluded.stage)"
		case "incoming_read":
			// A restored read is local history. Never send an old receipt again.
			args[len(args)-1] = 1
			query += " ON CONFLICT DO NOTHING"
		default:
			query += " ON CONFLICT DO NOTHING"
		}
		return q.exec(query, args...)
	}
	return errBackupInvalid
}

func (a *account) applyBackupContactNames(ctx context.Context, owner string, byPeer map[string]contact, peers ...string) error {
	rows, err := a.contactRows(ctx, "SELECT peer,name,phone FROM backup_contact WHERE owner=?", "peer"+selectedPeers, owner, peers)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var peer, name, phone string
		if err = rows.Scan(&peer, &name, &phone); err != nil {
			return err
		}
		if person, ok := byPeer[peer]; ok && (person.Name == "" || person.Name == peer) {
			if name != "" {
				person.Name = name
			}
			if person.Phone == "" {
				person.Phone = phone
			}
			byPeer[peer] = person
		}
	}
	return rows.Err()
}
