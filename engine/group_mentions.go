package main

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

type mentionTarget struct {
	text string
	id   uuid.UUID
}

func buildMentions(body string, targets []mentionTarget) (string, []*signalpb.BodyRange) {
	if !strings.Contains(body, "@") || len(targets) == 0 {
		return body, nil
	}
	slices.SortFunc(targets, func(a, b mentionTarget) int { return len(b.text) - len(a.text) })
	var output strings.Builder
	var ranges []*signalpb.BodyRange
	var offset uint32
	for i := 0; i < len(body); {
		next, size := utf8.DecodeRuneInString(body[i:])
		if next == '@' && len(ranges) < 50 {
			prior, _ := utf8.DecodeLastRuneInString(body[:i])
			boundary := i == 0 || unicode.IsSpace(prior) || strings.ContainsRune("([{", prior)
			if boundary {
				matched := false
				for _, target := range targets {
					if !strings.HasPrefix(body[i:], target.text) {
						continue
					}
					end := i + len(target.text)
					after, _ := utf8.DecodeRuneInString(body[end:])
					if end < len(body) && !unicode.IsSpace(after) && !strings.ContainsRune(".,!?;:)]}", after) {
						continue
					}
					id := target.id
					ranges = append(ranges, &signalpb.BodyRange{Start: proto.Uint32(offset), Length: proto.Uint32(1),
						AssociatedValue: &signalpb.BodyRange_MentionAciBinary{MentionAciBinary: id[:]}})
					output.WriteRune('\ufffc')
					offset++
					i = end
					matched = true
					break
				}
				if matched {
					continue
				}
			}
		}
		output.WriteRune(next)
		offset++
		if next > 0xffff {
			offset++
		}
		i += size
	}
	return output.String(), ranges
}

func groupMentions(ctx context.Context, cli *signalmeow.Client, g *signalmeow.Group, m *signalpb.DataMessage) {
	if m == nil || !strings.Contains(m.GetBody(), "@") || len(m.BodyRanges) != 0 {
		return
	}
	people, err := cli.Store.RecipientStore.LoadAllContacts(ctx)
	if err != nil {
		return
	}
	names := map[uuid.UUID]string{}
	for _, person := range people {
		if person.ACI != uuid.Nil {
			names[person.ACI] = strings.TrimSpace(contactName(person, ""))
		}
	}
	unique := map[string]uuid.UUID{}
	for _, member := range g.Members {
		if name := names[member.ACI]; name != "" {
			token := "@" + name
			if _, found := unique[token]; found {
				unique[token] = uuid.Nil
			} else {
				unique[token] = member.ACI
			}
		}
	}
	targets := make([]mentionTarget, 0, len(unique))
	for name, id := range unique {
		if id != uuid.Nil {
			targets = append(targets, mentionTarget{text: name, id: id})
		}
	}
	body, ranges := buildMentions(m.GetBody(), targets)
	if len(ranges) != 0 {
		m.Body = proto.String(body)
		m.BodyRanges = ranges
		if m.GetRequiredProtocolVersion() < uint32(signalpb.DataMessage_MENTIONS) {
			m.RequiredProtocolVersion = proto.Uint32(uint32(signalpb.DataMessage_MENTIONS))
		}
	}
}

type mentionNames interface {
	QueryRow(query string, args ...any) *sql.Row
}

func mentionDisplay(db mentionNames, owner string, m *signalpb.DataMessage) string {
	if len(m.BodyRanges) == 0 || !strings.ContainsRune(m.GetBody(), '\ufffc') {
		return m.GetBody()
	}
	chars := utf16.Encode([]rune(m.GetBody()))
	replacements := make(map[int]string)
	for _, r := range m.BodyRanges {
		at := int64(r.GetStart())
		if r.GetLength() != 1 || at >= int64(len(chars)) || chars[at] != '\ufffc' {
			continue
		}
		id := authorACI(r.GetMentionAciBinary(), r.GetMentionAci())
		if id == "" {
			continue
		}
		var name string
		_ = db.QueryRow(`SELECT coalesce(nullif(nickname,''),nullif(contact_name,''),nullif(profile_name,''),nullif(e164_number,''),'')
            FROM signalmeow_recipients WHERE account_id=? AND aci_uuid=?`, owner, id).Scan(&name)
		if name == "" {
			name = id
		}
		replacements[int(at)] = "@" + name
	}
	output := make([]uint16, 0, len(chars))
	for i, value := range chars {
		if label, ok := replacements[i]; ok {
			output = append(output, utf16.Encode([]rune(label))...)
		} else {
			output = append(output, value)
		}
	}
	return string(utf16.Decode(output))
}
