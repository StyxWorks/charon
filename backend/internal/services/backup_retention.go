package services

import (
	"sort"
	"time"
)

// retentionCandidate holds the normalized metadata retention uses to decide
// which archives to delete. Both CleanupOldBackups and pruneRemoteRetention
// pass entries through selectBackupsToPrune so local and remote cleanup share
// one rule.
type retentionCandidate struct {
	key          string
	name         string
	modTime      time.Time
	backupType   string
	completeness string
	uploaded     bool
}

func (c retentionCandidate) isRegularProtectionEligible() bool {
	if c.uploaded {
		return false
	}
	return c.backupType == "" || c.backupType == "manual" || c.backupType == "scheduled"
}

// selectBackupsToPrune returns the subset of entries that retention should
// delete:
//   - pre_restore entries are never pruned.
//   - pre_delete entries keep the newest maxPreDeleteBackups among themselves.
//   - All other entries form the regular pool, sorted newest-first, keeping
//     the newest keep entries. If none of the kept entries is a complete
//     non-uploaded regular backup (manual, scheduled, or unmarked legacy), the
//     newest older complete one is also protected. If no complete non-uploaded
//     regular backup exists anywhere, the newest unknown one is protected
//     instead.
func selectBackupsToPrune(entries []retentionCandidate, keep int) []retentionCandidate {
	if keep < 1 {
		keep = 1
	}

	var regular, preDelete []retentionCandidate
	for _, entry := range entries {
		switch entry.backupType {
		case "pre_restore":
			// Restore safety archives never auto-expire (spec §3.5 S1).
		case "pre_delete":
			preDelete = append(preDelete, entry)
		default:
			regular = append(regular, entry)
		}
	}

	sortNewestFirst := func(items []retentionCandidate) {
		sort.SliceStable(items, func(i, j int) bool {
			return items[i].modTime.After(items[j].modTime)
		})
	}

	sortNewestFirst(regular)
	sortNewestFirst(preDelete)

	var victims []retentionCandidate
	if len(regular) > keep {
		hasKeptComplete := false
		for _, entry := range regular[:keep] {
			if entry.isRegularProtectionEligible() && entry.completeness == BackupCompletenessComplete {
				hasKeptComplete = true
				break
			}
		}

		protectedIdx := -1
		if !hasKeptComplete {
			newestUnknownIdx := -1
			for i := 0; i < len(regular); i++ {
				entry := regular[i]
				if !entry.isRegularProtectionEligible() {
					continue
				}
				if entry.completeness == BackupCompletenessComplete {
					protectedIdx = i
					break
				}
				if newestUnknownIdx == -1 && entry.completeness == BackupCompletenessUnknown {
					newestUnknownIdx = i
				}
			}
			if protectedIdx == -1 {
				protectedIdx = newestUnknownIdx
			}
		}

		for i := keep; i < len(regular); i++ {
			if i == protectedIdx {
				continue
			}
			victims = append(victims, regular[i])
		}
	}

	if len(preDelete) > maxPreDeleteBackups {
		victims = append(victims, preDelete[maxPreDeleteBackups:]...)
	}

	return victims
}
