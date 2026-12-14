package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const pollSchema = `
CREATE TABLE IF NOT EXISTS group_poll (
 message INTEGER PRIMARY KEY REFERENCES message(id) ON DELETE CASCADE,
 options BLOB NOT NULL, multiple INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS group_poll_vote (
 owner TEXT NOT NULL, peer TEXT NOT NULL, author TEXT NOT NULL, target INTEGER NOT NULL,
 voter TEXT NOT NULL, count INTEGER NOT NULL, stamp INTEGER NOT NULL, choices BLOB NOT NULL,
 PRIMARY KEY(owner,peer,author,target,voter));
CREATE TABLE IF NOT EXISTS group_poll_end (
 owner TEXT NOT NULL, peer TEXT NOT NULL, author TEXT NOT NULL, target INTEGER NOT NULL,
 stamp INTEGER NOT NULL, PRIMARY KEY(owner,peer,author,target));
`

type groupPollView struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Counts   []int    `json:"counts"`
	Mine     []uint32 `json:"mine"`
	Multiple bool     `json:"multiple"`
	Closed   bool     `json:"closed"`
	Own      bool     `json:"own"`
}

func validPoll(question string, options []string) bool {
	if strings.TrimSpace(question) == "" || len(question) > 2048 || len(options) < 2 || len(options) > 20 {
		return false
	}
	for _, value := range options {
		if strings.TrimSpace(value) == "" || len(value) > 512 {
			return false
		}
	}
	return true
}

func storePollChange(tx *sql.Tx, owner, peer, sender string, message *signalpb.DataMessage) (isChange, changed bool, err error) {
	if _, group := groupID(peer); !group {
		return false, false, nil
	}
	var res sql.Result
	switch {
	case message.GetPollVote() != nil:
		vote := message.GetPollVote()
		author, parseErr := uuid.FromBytes(vote.GetTargetAuthorAciBinary())
		if parseErr != nil || author == uuid.Nil || !validReceiptTime(vote.GetTargetSentTimestamp()) ||
			!validReceiptTime(message.GetTimestamp()) || len(vote.GetOptionIndexes()) > 20 {
			return true, false, nil
		}
		choices, err := json.Marshal(vote.GetOptionIndexes())
		if err != nil {
			return true, false, err
		}
		res, err = tx.Exec(`INSERT INTO group_poll_vote VALUES(?,?,?,?,?,?,?,?)
            ON CONFLICT(owner,peer,author,target,voter) DO UPDATE SET count=excluded.count,stamp=excluded.stamp,choices=excluded.choices
            WHERE (excluded.count,excluded.stamp)>(count,stamp)`,
			owner, peer, author.String(), vote.GetTargetSentTimestamp(), sender, vote.GetVoteCount(), message.GetTimestamp(), choices)
		if err != nil {
			return true, false, err
		}
	case message.GetPollTerminate() != nil:
		target := message.GetPollTerminate().GetTargetSentTimestamp()
		if !validReceiptTime(target) || !validReceiptTime(message.GetTimestamp()) || target >= message.GetTimestamp() {
			return true, false, nil
		}
		res, err = tx.Exec(`INSERT INTO group_poll_end VALUES(?,?,?,?,?)
            ON CONFLICT(owner,peer,author,target) DO UPDATE SET stamp=excluded.stamp WHERE excluded.stamp<stamp`,
			owner, peer, sender, target, message.GetTimestamp())
		if err != nil {
			return true, false, err
		}
	default:
		return false, false, nil
	}
	n, err := res.RowsAffected()
	return true, n > 0, err
}

func (a *account) groupPoll(ctx context.Context, r command) (groupPollView, string, uint64, uint32, error) {
	out := groupPollView{Mine: []uint32{}}
	var raw []byte
	var author string
	var sent, closedAt uint64
	err := a.db.QueryRowContext(ctx, `SELECT m.body,p.options,p.multiple,m.sender,m.sent,coalesce(e.stamp,0)
        FROM live_message m JOIN group_poll p ON p.message=m.id
        LEFT JOIN group_poll_end e ON e.owner=m.owner AND e.peer=m.peer AND e.author=m.sender AND e.target=m.sent
        WHERE m.owner=? AND m.peer=? AND m.id=?`, r.Owner, r.Peer, r.Message).
		Scan(&out.Question, &raw, &out.Multiple, &author, &sent, &closedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = errors.New("Ankieta jest niedostępna.")
	}
	if err != nil {
		return out, author, sent, 0, err
	}
	if err = json.Unmarshal(raw, &out.Options); err != nil {
		return out, author, sent, 0, err
	}
	out.Closed, out.Own = closedAt != 0, author == r.Owner
	out.Counts = make([]int, len(out.Options))
	votes, err := a.db.QueryContext(ctx, `SELECT voter,count,choices FROM group_poll_vote WHERE owner=? AND peer=? AND author=? AND target=?
        AND (?=0 OR stamp<=?)`, r.Owner, r.Peer, author, sent, closedAt, closedAt)
	if err != nil {
		return out, author, sent, 0, err
	}
	defer votes.Close()
	var count uint32
	for votes.Next() {
		var voter string
		var version uint32
		var payload []byte
		if err = votes.Scan(&voter, &version, &payload); err != nil {
			return out, author, sent, 0, err
		}
		var choices []uint32
		if json.Unmarshal(payload, &choices) != nil || (!out.Multiple && len(choices) > 1) {
			continue
		}
		used := map[uint32]bool{}
		for _, index := range choices {
			if int64(index) >= int64(len(out.Options)) || used[index] {
				continue
			}
			used[index] = true
			out.Counts[index]++
			if voter == r.Owner {
				out.Mine = append(out.Mine, index)
			}
		}
		if voter == r.Owner {
			count = version
		}
	}
	return out, author, sent, count, votes.Err()
}

func (a *account) sendGroupPoll(ctx context.Context, cli *signalmeow.Client, r command) (any, error) {
	if _, ok := groupID(r.Peer); !ok {
		return nil, errors.New("Ankiety są dostępne w grupach.")
	}
	msg := &signalpb.DataMessage{
		Timestamp:               proto.Uint64(uint64(time.Now().UnixMilli())),
		RequiredProtocolVersion: proto.Uint32(uint32(signalpb.DataMessage_POLLS)),
	}
	if r.Op == "groupPollCreate" {
		if !validPoll(r.Text, r.Options) {
			return nil, errors.New("Wpisz pytanie i od 2 do 20 odpowiedzi.")
		}
		msg.PollCreate = &signalpb.DataMessage_PollCreate{Question: proto.String(r.Text), Options: r.Options, AllowMultiple: proto.Bool(r.Multiple)}
	} else {
		poll, author, sent, count, err := a.groupPoll(ctx, r)
		if err != nil {
			return nil, err
		}
		if poll.Closed {
			return nil, errors.New("Ankieta została zakończona.")
		}
		if r.Op == "groupPollClose" {
			if !poll.Own {
				return nil, errors.New("Tylko autor może zakończyć ankietę.")
			}
			msg.PollTerminate = &signalpb.DataMessage_PollTerminate{TargetSentTimestamp: proto.Uint64(sent)}
		} else {
			if len(r.Votes) > 20 || (!poll.Multiple && len(r.Votes) > 1) || count == ^uint32(0) {
				return nil, errors.New("Wybierz prawidłową odpowiedź.")
			}
			for _, index := range r.Votes {
				if int64(index) >= int64(len(poll.Options)) {
					return nil, errors.New("Wybierz prawidłową odpowiedź.")
				}
			}
			authorID, err := uuid.Parse(author)
			if err != nil {
				return nil, err
			}
			msg.PollVote = &signalpb.DataMessage_PollVote{TargetAuthorAciBinary: authorID[:],
				TargetSentTimestamp: proto.Uint64(sent), OptionIndexes: r.Votes, VoteCount: proto.Uint32(count + 1)}
		}
	}
	target, err := a.sendDestination(ctx, cli, r.Owner, r.Peer)
	if err != nil {
		return nil, err
	}
	if err = a.sendData(ctx, cli, r.Owner, r.Peer, target, msg); err != nil {
		return nil, err
	}
	if r.Message == 0 {
		return true, nil
	}
	view, _, _, _, err := a.groupPoll(ctx, r)
	return view, err
}
