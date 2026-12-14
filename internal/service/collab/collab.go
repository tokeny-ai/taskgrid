package collab

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"taskgrid/internal/platform/ports"
)

type wsClient struct {
	tenantID          string
	workspaceID       string
	userID            string
	keyID             string
	allowPrivateVault bool
	conn              *websocket.Conn
	sendCh            chan []byte
	closeOnce         sync.Once
}

func (c *wsClient) closeWith(code websocket.StatusCode, reason string) {
	c.closeOnce.Do(func() {
		go func() {
			_ = c.conn.Close(code, reason)
		}()
	})
}

func (c *wsClient) closeImmediate() {
	c.closeOnce.Do(func() {
		_ = c.conn.CloseNow()
	})
}

type userUndoHistory struct {
	undo []ports.UndoCommand
	redo []ports.UndoCommand
}

// Hub implements ports.RoomBroadcaster with strict private-unicast vs team-broadcast isolation,
// bounded per-client send queues, <5ms RevokePrincipal eviction, and per-user causal Undo/Redo stacks (D04 §5).
type Hub struct {
	mu      sync.RWMutex
	rooms   map[string]map[*wsClient]struct{} // key: tenantID + ":" + workspaceID
	history map[string]*userUndoHistory       // key: tenantID + ":" + workspaceID + ":" + userID
	onCount func(delta int64)
}

func NewHub(onCount func(delta int64)) *Hub {
	return &Hub{
		rooms:   make(map[string]map[*wsClient]struct{}),
		history: make(map[string]*userUndoHistory),
		onCount: onCount,
	}
}

func roomKey(tenantID, workspaceID string) string {
	return tenantID + ":" + workspaceID
}

func historyKey(tenantID, workspaceID, userID string) string {
	return tenantID + ":" + workspaceID + ":" + userID
}

// ServeWS upgrades an authenticated same-origin WebSocket connection and registers it in the workspace room.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request, tenantID, workspaceID, userID, keyID string, allowPrivateVault bool) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: false, // Enforces same-origin Origin header check!
	})
	if err != nil {
		return
	}
	client := &wsClient{
		tenantID:          tenantID,
		workspaceID:       workspaceID,
		userID:            userID,
		keyID:             keyID,
		allowPrivateVault: allowPrivateVault,
		conn:              conn,
		sendCh:            make(chan []byte, 64),
	}

	const (
		maxWSPerUserInRoom = 8
		maxWSPerRoom       = 128
	)
	rk := roomKey(tenantID, workspaceID)
	h.mu.Lock()
	peers := h.rooms[rk]
	if len(peers) >= maxWSPerRoom {
		h.mu.Unlock()
		client.closeWith(websocket.StatusPolicyViolation, "room_ws_limit_reached")
		return
	}
	userConns := 0
	for p := range peers {
		if p.userID == userID {
			userConns++
		}
	}
	if userConns >= maxWSPerUserInRoom {
		h.mu.Unlock()
		client.closeWith(websocket.StatusPolicyViolation, "user_ws_limit_reached")
		return
	}
	if h.rooms[rk] == nil {
		h.rooms[rk] = make(map[*wsClient]struct{})
	}
	h.rooms[rk][client] = struct{}{}
	h.mu.Unlock()
	if h.onCount != nil {
		h.onCount(1)
	}

	defer func() {
		h.mu.Lock()
		if peers, ok := h.rooms[rk]; ok {
			delete(peers, client)
			if len(peers) == 0 {
				delete(h.rooms, rk)
			}
		}
		h.mu.Unlock()
		if h.onCount != nil {
			h.onCount(-1)
		}
		client.closeWith(websocket.StatusNormalClosure, "closed")
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Writer pump
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-client.sendCh:
				if !ok {
					return
				}
				wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
				err := conn.Write(wCtx, websocket.MessageText, msg)
				wCancel()
				if err != nil {
					cancel()
					return
				}
			case <-ticker.C:
				pCtx, pCancel := context.WithTimeout(ctx, 5*time.Second)
				err := conn.Ping(pCtx)
				pCancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Reader loop (keeps connection alive and responds to close frames)
	for {
		_, _, err := conn.Read(ctx)
		if err != nil {
			return
		}
	}
}

// Publish fans out realtime mutations while enforcing ZERO leakage of private events to other members!
func (h *Hub) Publish(ev ports.RoomEvent) {
	if ev.UndoCmd != nil && ev.ActorUserID != "" {
		h.PushUndo(ev.TenantID, ev.WorkspaceID, ev.ActorUserID, *ev.UndoCmd)
	}

	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}

	rk := roomKey(ev.TenantID, ev.WorkspaceID)
	h.mu.RLock()
	peers := h.rooms[rk]
	targets := make([]*wsClient, 0, len(peers))
	for cl := range peers {
		// SECURITY REDLINE: private events are STRICTLY unicast ONLY to OwnerUserID WITH allowPrivateVault!
		if ev.Visibility == "private" {
			if !cl.allowPrivateVault || cl.userID != ev.OwnerUserID || ev.OwnerUserID == "" {
				continue
			}
		}
		targets = append(targets, cl)
	}
	h.mu.RUnlock()

	for _, cl := range targets {
		select {
		case cl.sendCh <- raw:
		default:
			// Slow consumer dropped cleanly; client will reconnect & pull snapshot
			cl.closeWith(websocket.StatusPolicyViolation, "slow_consumer")
		}
	}
}

// RevokePrincipal immediately evicts matching WS connections (< 5ms local latency, D04 §5 & D08 §6.1).
func (h *Hub) RevokePrincipal(tenantID, workspaceID, userID, keyID string, closeCode int, reason string) {
	h.mu.RLock()
	var victims []*wsClient
	for rk, peers := range h.rooms {
		if workspaceID != "" && rk != roomKey(tenantID, workspaceID) {
			continue
		}
		for cl := range peers {
			if cl.tenantID != tenantID {
				continue
			}
			if userID != "" && cl.userID != userID {
				continue
			}
			if keyID != "" && cl.keyID != keyID {
				continue
			}
			victims = append(victims, cl)
		}
	}
	h.mu.RUnlock()

	wsCode := websocket.StatusCode(closeCode)
	if wsCode < 1000 {
		wsCode = 4403
	}
	for _, v := range victims {
		v.closeWith(wsCode, reason)
		v.closeImmediate()
	}
	if userID != "" {
		h.mu.Lock()
		tenantPrefix := tenantID + ":"
		userSuffix := ":" + userID
		for hk := range h.history {
			if workspaceID != "" {
				if hk == historyKey(tenantID, workspaceID, userID) {
					delete(h.history, hk)
				}
			} else if len(hk) > len(tenantPrefix)+len(userSuffix) &&
				hk[:len(tenantPrefix)] == tenantPrefix &&
				hk[len(hk)-len(userSuffix):] == userSuffix {
				delete(h.history, hk)
			}
		}
		h.mu.Unlock()
	}
}

func (h *Hub) PushUndo(tenantID, workspaceID, userID string, cmd ports.UndoCommand) {
	hk := historyKey(tenantID, workspaceID, userID)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.history) >= 1024 {
		// Hard cap undo stacks to bound memory strictly under container limit
		evicted := 0
		for k := range h.history {
			if k != hk {
				delete(h.history, k)
				evicted++
				if evicted >= 64 {
					break
				}
			}
		}
	}
	st := h.history[hk]
	if st == nil {
		st = &userUndoHistory{}
		h.history[hk] = st
	}
	st.undo = append(st.undo, cmd)
	if len(st.undo) > 50 {
		st.undo = st.undo[len(st.undo)-50:]
	}
	st.redo = nil // New forward edit clears redo branch
}

func (h *Hub) PopUndo(tenantID, workspaceID, userID string) (ports.UndoCommand, bool) {
	hk := historyKey(tenantID, workspaceID, userID)
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.history[hk]
	if st == nil || len(st.undo) == 0 {
		return ports.UndoCommand{}, false
	}
	last := st.undo[len(st.undo)-1]
	st.undo = st.undo[:len(st.undo)-1]
	st.redo = append(st.redo, last)
	return last, true
}

func (h *Hub) PopRedo(tenantID, workspaceID, userID string) (ports.UndoCommand, bool) {
	hk := historyKey(tenantID, workspaceID, userID)
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.history[hk]
	if st == nil || len(st.redo) == 0 {
		return ports.UndoCommand{}, false
	}
	last := st.redo[len(st.redo)-1]
	st.redo = st.redo[:len(st.redo)-1]
	st.undo = append(st.undo, last)
	return last, true
}
