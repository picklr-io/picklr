// Package schemas embeds Picklr's PKL schemas so the CLI can resolve them
// without a checkout of this repository.
//
// Configurations reference them through the "picklr:" scheme, for example:
//
//	amends "picklr:/Config.pkl"
//	import "picklr:/aws/S3.pkl"
package schemas

import "embed"

// Scheme is the PKL module URI scheme under which the embedded schemas are served.
const Scheme = "picklr"

// FS holds every PKL schema shipped with Picklr.
//
//go:embed *.pkl aws/*.pkl dns/*.pkl docker/*.pkl local/*.pkl null/*.pkl archive/*.pkl cloudinit/*.pkl external/*.pkl http/*.pkl random/*.pkl picklr/*.pkl time/*.pkl tls/*.pkl
var FS embed.FS
