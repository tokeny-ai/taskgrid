package crypto

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
)

// ComputeConfirmParamsHash computes a collision-free length-prefixed canonical SHA-256 digest
// for L3 high-risk human confirmation tokens (`tkg_cfm_...`) per D01 §5.2 & §6.4.3:
//   - "workspace.delete"         -> canonicalParams: {"workspaceSlugConfirm": slug}
//   - "auth.purge_private_vault" -> canonicalParams: {"confirmPhrase": "PURGE-PRIVATE"}
//   - "bridge.delete_connection" -> canonicalParams: {"connectionId": connID} / {"cleanupMode": mode}
//   - "gov.offboard_transfer"    -> canonicalParams: {"departingUserId": fromUID, "targetUserId": toUID}
//
// Each field is encoded as `<byte_len>:<utf8_value>\n` before hashing, making delimiter injection
// or key/value boundary shifting mathematically impossible.
func ComputeConfirmParamsHash(action, workspaceID, targetID string, canonicalParams map[string]string) string {
	keys := make([]string, 0, len(canonicalParams))
	for k := range canonicalParams {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	b.Grow(128 + len(keys)*48)
	writeLP := func(s string) {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
		b.WriteByte('\n')
	}

	writeLP(action)
	writeLP(workspaceID)
	writeLP(targetID)
	// Explicitly write parameter count so empty/trailing ambiguity cannot alias across shapes.
	writeLP(strconv.Itoa(len(keys)))
	for _, k := range keys {
		writeLP(k)
		writeLP(canonicalParams[k])
	}

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
