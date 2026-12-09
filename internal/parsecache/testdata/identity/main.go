// Command identity prints the parse cache identity this build computes. The
// identity test builds it with and without the probe build tag.
package main

import (
	"encoding/hex"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/parsecache"
)

func main() {
	id := parsecache.Identity()
	fmt.Println(hex.EncodeToString(id[:]))
}
