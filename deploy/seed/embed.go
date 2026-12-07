// Package seed embeds the sample dataset SQL so querylens-index can load it into a remote database.
package seed

import "embed"

// Files holds the seed scripts; they run in lexical order.
//
//go:embed *.sql
var Files embed.FS
