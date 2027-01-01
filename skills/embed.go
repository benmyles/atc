// Package skills provides the user setup and project role guides bundled with ATC.
package skills

import "embed"

//go:embed atc-setup/SKILL.md atc-lead/SKILL.md atc-worker/SKILL.md
var Files embed.FS
