package services

// A reduced port of the fake homeserver in the Hermes e2ee module's tests: one room, the calls Setup and
// Encrypt make, what a mautrix OlmMachine needs to be a recipient, and the room send endpoint.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	fakeRoom      = id.RoomID("!room:example.org")
	fakeBot       = id.UserID("@bot:example.org")
	fakeAlice     = id.UserID("@alice:example.org")
	fakeBob       = id.UserID("@bob:example.org")
	fakeBotDevice = id.DeviceID("CHARON")
)

type jsonObject = map[string]any

type fakeDeviceID struct {
	user   id.UserID
	device id.DeviceID
}

type fakeToDevice struct {
	Type    string
	Sender  id.UserID
	Content json.RawMessage
}

// fakePost is one room event that was posted.
type fakePost struct {
	Room      id.RoomID
	EventType string
	Body      []byte
}

type fakeHomeserver struct {
	server *httptest.Server
	mux    *http.ServeMux

	mu       sync.Mutex
	requests []string
	posts    []fakePost
	// onSend, when set, answers a room send in place of the homeserver. The post is recorded either way.
	onSend func(w http.ResponseWriter, r *http.Request)
	// intercept, when set, sees every request first and reports whether it answered it.
	intercept   func(w http.ResponseWriter, r *http.Request) bool
	tokens      map[string]fakeDeviceID
	encryption  jsonObject // content of m.room.encryption, nil if unset
	members     map[id.UserID]string
	devices     map[id.UserID]map[id.DeviceID]jsonObject
	master      map[id.UserID]jsonObject
	selfSigning map[id.UserID]jsonObject
	userSigning map[id.UserID]jsonObject
	oneTimeKeys map[fakeDeviceID]map[string]any
	inbox       map[fakeDeviceID][]fakeToDevice
	accountData map[id.UserID]map[string]json.RawMessage
}

func newFakeMatrixHomeserver(t *testing.T) *fakeHomeserver {
	t.Helper()
	hs := &fakeHomeserver{
		tokens:      map[string]fakeDeviceID{},
		encryption:  jsonObject{"algorithm": "m.megolm.v1.aes-sha2"},
		members:     map[id.UserID]string{},
		devices:     map[id.UserID]map[id.DeviceID]jsonObject{},
		master:      map[id.UserID]jsonObject{},
		selfSigning: map[id.UserID]jsonObject{},
		userSigning: map[id.UserID]jsonObject{},
		oneTimeKeys: map[fakeDeviceID]map[string]any{},
		inbox:       map[fakeDeviceID][]fakeToDevice{},
		accountData: map[id.UserID]map[string]json.RawMessage{},
		mux:         http.NewServeMux(),
	}
	const prefix = "/_matrix/client/v3"
	hs.mux.HandleFunc("GET "+prefix+"/account/whoami", hs.whoami)
	hs.mux.HandleFunc("GET "+prefix+"/rooms/{room}/state/{type}/{$}", hs.roomState)
	hs.mux.HandleFunc("GET "+prefix+"/rooms/{room}/members", hs.roomMembers)
	hs.mux.HandleFunc("PUT "+prefix+"/rooms/{room}/send/{type}/{txn}", hs.roomSend)
	hs.mux.HandleFunc("POST "+prefix+"/keys/query", hs.keysQuery)
	hs.mux.HandleFunc("POST "+prefix+"/keys/upload", hs.keysUpload)
	hs.mux.HandleFunc("POST "+prefix+"/keys/claim", hs.keysClaim)
	hs.mux.HandleFunc("POST "+prefix+"/keys/device_signing/upload", hs.signingUpload)
	hs.mux.HandleFunc("POST "+prefix+"/keys/signatures/upload", hs.signaturesUpload)
	hs.mux.HandleFunc("PUT "+prefix+"/sendToDevice/{type}/{txn}", hs.sendToDevice)
	hs.mux.HandleFunc("GET "+prefix+"/user/{user}/account_data/{type}", hs.getAccountData)
	hs.mux.HandleFunc("PUT "+prefix+"/user/{user}/account_data/{type}", hs.putAccountData)
	hs.server = hs.serve(t)
	return hs
}

// serve starts another listener over the same homeserver, so a test can move the provider's address.
func (hs *fakeHomeserver) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		hs.mu.Lock()
		hs.requests = append(hs.requests, r.Method+" "+r.URL.Path)
		count := len(hs.requests)
		intercept := hs.intercept
		hs.mu.Unlock()
		if count > 2000 {
			fakeReply(w, http.StatusInternalServerError, jsonObject{"errcode": "M_UNKNOWN", "error": "too many requests"})
			return
		}
		if intercept != nil && intercept(w, r) {
			return
		}
		hs.mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func fakeReply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (hs *fakeHomeserver) requestCount() int {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	return len(hs.requests)
}

// posted returns the room events posted so far.
func (hs *fakeHomeserver) posted() []fakePost {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	return slices.Clone(hs.posts)
}

func (hs *fakeHomeserver) caller(r *http.Request) fakeDeviceID {
	return hs.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
}

func (hs *fakeHomeserver) addToken(token string, user id.UserID, device id.DeviceID) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	hs.tokens[token] = fakeDeviceID{user, device}
}

func (hs *fakeHomeserver) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, v)
	}
	if err != nil {
		fakeReply(w, http.StatusBadRequest, jsonObject{"errcode": "M_NOT_JSON", "error": "not JSON"})
	}
	return err == nil
}

func (hs *fakeHomeserver) whoami(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	caller := hs.caller(r)
	if caller.user == "" {
		fakeReply(w, http.StatusUnauthorized, jsonObject{"errcode": "M_UNKNOWN_TOKEN", "error": "unknown token"})
		return
	}
	fakeReply(w, http.StatusOK, jsonObject{"user_id": caller.user, "device_id": caller.device})
}

func (hs *fakeHomeserver) roomState(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	if r.PathValue("type") == "m.room.encryption" && hs.encryption != nil {
		fakeReply(w, http.StatusOK, hs.encryption)
		return
	}
	fakeReply(w, http.StatusNotFound, jsonObject{"errcode": "M_NOT_FOUND", "error": "no such state"})
}

func (hs *fakeHomeserver) roomMembers(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	chunk := []jsonObject{}
	for _, userID := range slices.Sorted(maps.Keys(hs.members)) {
		chunk = append(chunk, jsonObject{
			"type": "m.room.member", "state_key": userID, "sender": userID,
			"room_id": r.PathValue("room"), "event_id": "$" + string(userID), "origin_server_ts": 1,
			"content": jsonObject{"membership": hs.members[userID]},
		})
	}
	fakeReply(w, http.StatusOK, jsonObject{"chunk": chunk})
}

func (hs *fakeHomeserver) roomSend(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		fakeReply(w, http.StatusBadRequest, jsonObject{"errcode": "M_NOT_JSON", "error": "unreadable"})
		return
	}
	hs.mu.Lock()
	hs.posts = append(hs.posts, fakePost{Room: id.RoomID(r.PathValue("room")), EventType: r.PathValue("type"), Body: body})
	onSend := hs.onSend
	hs.mu.Unlock()
	if onSend != nil {
		onSend(w, r)
		return
	}
	fakeReply(w, http.StatusOK, jsonObject{"event_id": "$sent"})
}

func (hs *fakeHomeserver) keysQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceKeys map[id.UserID][]id.DeviceID `json:"device_keys"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	answer := map[string]jsonObject{"device_keys": {}, "master_keys": {}, "self_signing_keys": {}, "user_signing_keys": {}}
	for userID := range req.DeviceKeys {
		user := string(userID)
		devices := map[id.DeviceID]jsonObject{}
		maps.Copy(devices, hs.devices[userID])
		answer["device_keys"][user] = devices
		for field, keys := range map[string]map[id.UserID]jsonObject{"master_keys": hs.master, "self_signing_keys": hs.selfSigning, "user_signing_keys": hs.userSigning} {
			if key, ok := keys[userID]; ok {
				answer[field][user] = key
			}
		}
	}
	fakeReply(w, http.StatusOK, answer)
}

func (hs *fakeHomeserver) keysUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceKeys  jsonObject     `json:"device_keys"`
		OneTimeKeys map[string]any `json:"one_time_keys"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	caller := hs.caller(r)
	if req.DeviceKeys != nil {
		if hs.devices[caller.user] == nil {
			hs.devices[caller.user] = map[id.DeviceID]jsonObject{}
		}
		hs.devices[caller.user][caller.device] = req.DeviceKeys
	}
	if hs.oneTimeKeys[caller] == nil {
		hs.oneTimeKeys[caller] = map[string]any{}
	}
	maps.Copy(hs.oneTimeKeys[caller], req.OneTimeKeys)
	fakeReply(w, http.StatusOK, jsonObject{"one_time_key_counts": jsonObject{"signed_curve25519": len(hs.oneTimeKeys[caller])}})
}

func (hs *fakeHomeserver) keysClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OneTimeKeys map[id.UserID]map[id.DeviceID]string `json:"one_time_keys"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	answer := map[id.UserID]map[id.DeviceID]any{}
	for userID, devices := range req.OneTimeKeys {
		for device := range devices {
			keys := hs.oneTimeKeys[fakeDeviceID{userID, device}]
			if len(keys) == 0 {
				continue
			}
			keyID := slices.Min(slices.Collect(maps.Keys(keys)))
			if answer[userID] == nil {
				answer[userID] = map[id.DeviceID]any{}
			}
			answer[userID][device] = jsonObject{keyID: keys[keyID]}
			delete(keys, keyID)
		}
	}
	fakeReply(w, http.StatusOK, jsonObject{"one_time_keys": answer})
}

func (hs *fakeHomeserver) signingUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Master      jsonObject `json:"master_key"`
		SelfSigning jsonObject `json:"self_signing_key"`
		UserSigning jsonObject `json:"user_signing_key"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	user := hs.caller(r).user
	hs.master[user], hs.selfSigning[user], hs.userSigning[user] = req.Master, req.SelfSigning, req.UserSigning
	fakeReply(w, http.StatusOK, jsonObject{})
}

func (hs *fakeHomeserver) signaturesUpload(w http.ResponseWriter, r *http.Request) {
	var req map[id.UserID]map[id.DeviceID]jsonObject
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	for userID, signed := range req {
		for device, upload := range signed {
			keys, ok := hs.devices[userID][device]
			if !ok {
				continue
			}
			all, _ := keys["signatures"].(jsonObject)
			added, _ := upload["signatures"].(jsonObject)
			for signer, signatures := range added {
				existing, _ := all[signer].(jsonObject)
				if existing == nil {
					existing = jsonObject{}
					all[signer] = existing
				}
				maps.Copy(existing, signatures.(jsonObject))
			}
		}
	}
	fakeReply(w, http.StatusOK, jsonObject{})
}

func (hs *fakeHomeserver) sendToDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Messages map[id.UserID]map[id.DeviceID]json.RawMessage `json:"messages"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	for userID, devices := range req.Messages {
		for device, content := range devices {
			to := fakeDeviceID{userID, device}
			hs.inbox[to] = append(hs.inbox[to], fakeToDevice{r.PathValue("type"), hs.caller(r).user, content})
		}
	}
	fakeReply(w, http.StatusOK, jsonObject{})
}

func (hs *fakeHomeserver) getAccountData(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	content, ok := hs.accountData[id.UserID(r.PathValue("user"))][r.PathValue("type")]
	if !ok {
		fakeReply(w, http.StatusNotFound, jsonObject{"errcode": "M_NOT_FOUND", "error": "no such account data"})
		return
	}
	fakeReply(w, http.StatusOK, content)
}

func (hs *fakeHomeserver) putAccountData(w http.ResponseWriter, r *http.Request) {
	var content json.RawMessage
	if !hs.decode(w, r, &content) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	user := hs.caller(r).user
	if hs.accountData[user] == nil {
		hs.accountData[user] = map[string]json.RawMessage{}
	}
	hs.accountData[user][r.PathValue("type")] = content
	fakeReply(w, http.StatusOK, jsonObject{})
}

// GetEncryptionEvent and the next three methods give the recipients their crypto.StateStore.
func (hs *fakeHomeserver) GetEncryptionEvent(context.Context, id.RoomID) (*event.EncryptionEventContent, error) {
	return &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}, nil
}

func (hs *fakeHomeserver) IsEncrypted(context.Context, id.RoomID) (bool, error) { return true, nil }

func (hs *fakeHomeserver) GetHistoryVisibility(context.Context, id.RoomID) (*event.HistoryVisibilityEventContent, error) {
	return nil, nil
}

func (hs *fakeHomeserver) FindSharedRooms(context.Context, id.UserID) ([]id.RoomID, error) {
	return nil, nil
}

// fakePeer is another Matrix client with encryption.
type fakePeer struct {
	hs     *fakeHomeserver
	client *mautrix.Client
	mach   *crypto.OlmMachine
}

// addDevice logs a new device in and uploads its keys. It is not cross-signed.
func (hs *fakeHomeserver) addDevice(t *testing.T, userID id.UserID, device id.DeviceID) *fakePeer {
	t.Helper()
	token := "fake-token-" + string(userID) + "-" + string(device)
	hs.addToken(token, userID, device)

	client, err := mautrix.NewClient(hs.server.URL, userID, token)
	require.NoError(t, err)
	client.DeviceID = device
	client.Client = hs.server.Client()
	discard := zerolog.New(io.Discard)
	mach := crypto.NewOlmMachine(client, &discard, crypto.NewMemoryStore(nil), hs)
	t.Cleanup(mach.Destroy)
	require.NoError(t, mach.Load(t.Context()))
	require.NoError(t, mach.ShareKeys(t.Context(), 0))
	return &fakePeer{hs: hs, client: client, mach: mach}
}

// signedBy signs this device with the self-signing key of keys.
func (p *fakePeer) signedBy(t *testing.T, keys *crypto.CrossSigningKeysCache) *fakePeer {
	t.Helper()
	p.mach.CrossSigningKeys = keys
	require.NoError(t, p.mach.SignOwnDevice(t.Context(), p.mach.OwnIdentity()))
	return p
}

// member adds a cross-signed user with one device to the room.
func (hs *fakeHomeserver) member(t *testing.T, userID id.UserID, device id.DeviceID) *fakePeer {
	t.Helper()
	p := hs.addDevice(t, userID, device)
	keys, err := p.mach.GenerateCrossSigningKeys()
	require.NoError(t, err)
	require.NoError(t, p.mach.PublishCrossSigningKeys(t.Context(), keys, nil))
	hs.mu.Lock()
	hs.members[userID] = "join"
	hs.mu.Unlock()
	return p.signedBy(t, keys)
}

// decrypt handles what was sent to the device and returns the body of the room event with the given content.
func (p *fakePeer) decrypt(t *testing.T, room id.RoomID, content []byte) (string, error) {
	t.Helper()
	to := fakeDeviceID{p.client.UserID, p.client.DeviceID}
	p.hs.mu.Lock()
	events := p.hs.inbox[to]
	delete(p.hs.inbox, to)
	p.hs.mu.Unlock()
	for _, sent := range events {
		evt := &event.Event{Sender: sent.Sender, Type: event.NewEventType(sent.Type), Content: event.Content{VeryRaw: []byte(sent.Content)}}
		evt.Type.Class = event.ToDeviceEventType
		require.NoError(t, evt.Content.ParseRaw(evt.Type))
		p.mach.HandleToDeviceEvent(t.Context(), evt)
	}
	evt := &event.Event{
		Sender: fakeBot, Type: event.EventEncrypted, RoomID: room,
		ID: id.EventID(fmt.Sprintf("$%x", sha256.Sum256(content))), Timestamp: 1,
		Content: event.Content{VeryRaw: content},
	}
	require.NoError(t, evt.Content.ParseRaw(evt.Type))
	plain, err := p.mach.DecryptMegolmEvent(t.Context(), evt)
	if err != nil {
		return "", err
	}
	body, _ := plain.Content.Raw["body"].(string)
	return body, nil
}
