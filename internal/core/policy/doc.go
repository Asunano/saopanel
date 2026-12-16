// Package policy implements the three-zone path allowlist (01 §7.3) plus the
// P9-5 full-root capability: Options.FullRoot classifies every absolute path as
// ZoneRoot and leaves the allowlist's managed/system gates out of the answer.
//
// M0-1 only reserves the package. M0-2 fills it with:
//
//	Clean → Abs → EvalSymlinks (not following the last element)
//	    → non-grantable floor check
//	    → per-zone mode (ro/rw) lookup, entry by entry
//
// Rules that must not be forgotten when filling it in: no string prefix
// matching, dot-entries and escaping symlinks never inherit the parent grant,
// files opened with O_NOFOLLOW, and the bypass test set (../, symlink,
// /proc/self/root, case folding, URL encoding, unicode homoglyph, bind mount,
// absolute escape) must all be rejected.
package policy
