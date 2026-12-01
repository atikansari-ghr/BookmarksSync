// Package guides embeds the Help & Guides articles (Markdown with front matter) and
// their screenshots, so the deployed server serves them without internet access. The
// same files are the repository's user and administrator guides; see README.md.
package guides

import "embed"

// FS holds user/*.md, admin/*.md and their images/ folders.
//
//go:embed user admin
var FS embed.FS
