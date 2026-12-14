package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/web"
)

func maxAttachmentPlaintext(ciphertextLimit int64) int64 {
	firstTooLarge := sort.Search(int(ciphertextLimit), func(size int) bool {
		_, encrypted := attachmentSizes(int64(size))
		return encrypted > ciphertextLimit
	})
	return int64(firstTooLarge) - 1
}

func signalUploadLimit(data []byte) int64 {
	var response struct {
		Config struct {
			MaxBytes json.Number `json:"global.attachments.maxBytes"`
		} `json:"config"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return 0
	}
	limit, err := response.Config.MaxBytes.Int64()
	if err != nil || limit <= 0 || limit > math.MaxInt32 {
		return 0
	}
	return max(0, maxAttachmentPlaintext(limit))
}

func (a *account) refreshAttachmentLimit(cli *signalmeow.Client, socket *web.SignalWebsocket) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	reply, err := socket.SendRequest(ctx, http.MethodGet, "/v2/config", nil, nil)
	if err != nil || reply.GetStatus() != http.StatusOK {
		return
	}
	limit := signalUploadLimit(reply.Body)
	if limit == 0 {
		return
	}
	a.mu.Lock()
	if a.client == cli {
		a.state.AttachmentLimit = limit
	}
	a.mu.Unlock()
}
