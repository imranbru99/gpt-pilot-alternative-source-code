//go:build !race

package patch

import "time"

const slow = 5 * time.Second
