package uihub

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/user"
	"strconv"
)

// OwnerID names the user this process runs as, for the hub's health answer:
// a `ui` joins only a hub with the same owner. It is a hash, so the answer,
// which anyone on the machine may read, does not carry the uid itself.
func OwnerID() string {
	id := ""
	if uid := os.Getuid(); uid >= 0 {
		id = "uid:" + strconv.Itoa(uid)
	} else if u, err := user.Current(); err == nil {
		id = "sid:" + u.Uid
	}
	sum := sha256.Sum256([]byte("graphlume-hub-owner\x00" + id))
	return hex.EncodeToString(sum[:8])
}
