package httpserver

import "time"

// IdleTimeout keeps an idle connection open longer than common gateways do, 60 seconds for Cilium
// and AWS. With equal limits, a gateway can reuse a connection just as the program closes it, and the
// caller gets a 503 from a healthy program.
const IdleTimeout = 2 * time.Minute
