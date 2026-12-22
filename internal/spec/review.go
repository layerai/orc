package spec

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ReviewApprove is the review an asset asks for with review: approve: a
// person approves the files its generator made, or files they made instead.
const ReviewApprove = "approve"

// ParseReviewTimeout reads an asset's review_timeout: a Go duration like 72h
// or 90m, or a whole number of days like 3d. An empty one is zero: no
// timeout.
func ParseReviewTimeout(raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}

	var d time.Duration
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil {
			return 0, fmt.Errorf("%q is not a duration like 72h or 3d", raw)
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(raw); err != nil {
			return 0, fmt.Errorf("%q is not a duration like 72h or 3d", raw)
		}
	}

	if d <= 0 {
		return 0, fmt.Errorf("%q must be longer than zero", raw)
	}

	return d, nil
}
