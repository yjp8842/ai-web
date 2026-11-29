package api

import "regexp"

// secretPattern finds NAME=value or "name": "value" pairs whose name looks
// like a key, token, password or secret. Group 1 is the prefix kept as is,
// group 2 the value that gets masked.
var secretPattern = regexp.MustCompile(`(?i)((?:api_?key|token|password|secret)["']?\s*[:=]\s*["']?)([A-Za-z0-9._~+/=-]{8,})`)
