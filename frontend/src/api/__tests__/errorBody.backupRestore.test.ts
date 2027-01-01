import { describe, expect, it } from 'vitest'

import { backupRestoreErrorMessage } from '../errorBody'

import type { TFunction } from 'i18next'

const translations: Record<string, string> = {
  'backups.restoreErrors.rolledBack': 'The restore failed. Your previous files were put back.',
  'backups.restoreErrors.rolledBackIncomplete':
    'The restore failed. Your previous files were put back, except for some that could not be read before the restore. Check them.',
  'backups.restoreErrors.rollbackFailed':
    'The restore failed and your previous files could not all be put back. Restore the safety backup by hand.',
  'backups.restoreErrors.safetyBackup': 'Safety backup: {{filename}}',
  'backups.restoreFailed': 'Failed to restore backup: {{error}}',
}

const t = ((key: string, opts?: Record<string, unknown>) => {
  const template = translations[key] ?? key
  return opts
    ? template.replace(/\{\{(\w+)\}\}/g, (_, name: string) => String(opts[name] ?? ''))
    : template
}) as unknown as TFunction

describe('backupRestoreErrorMessage', () => {
  it('translates backup_restore_rolled_back', () => {
    expect(
      backupRestoreErrorMessage(
        new Error('The restore failed. Your previous files were put back: permission denied'),
        'backup_restore_rolled_back',
        t
      )
    ).toBe('The restore failed. Your previous files were put back.')
  })

  it('translates backup_restore_rolled_back_incomplete and preserves the safety backup filename', () => {
    expect(
      backupRestoreErrorMessage(
        new Error(
          'The restore failed. Your previous files were put back, except for some that could not be read before the restore. Check them (safety backup "backup_2027-01-01-pre_restore-incomplete.zip"): disk error'
        ),
        'backup_restore_rolled_back_incomplete',
        t
      )
    ).toBe(
      'The restore failed. Your previous files were put back, except for some that could not be read before the restore. Check them. Safety backup: backup_2027-01-01-pre_restore-incomplete.zip'
    )
  })

  it('translates backup_restore_rollback_failed and preserves the safety backup filename', () => {
    expect(
      backupRestoreErrorMessage(
        new Error(
          'The restore failed and your previous files could not all be put back. Restore the safety backup "backup_2027-01-01-pre_restore-complete.zip" by hand (rollback error: eio): disk error'
        ),
        'backup_restore_rollback_failed',
        t
      )
    ).toBe(
      'The restore failed and your previous files could not all be put back. Restore the safety backup by hand. Safety backup: backup_2027-01-01-pre_restore-complete.zip'
    )
  })

  it('appends the raw message when a safety-backup outcome message has no quoted backup name', () => {
    expect(
      backupRestoreErrorMessage(
        new Error('custom detail mentioning safety.zip'),
        'backup_restore_rollback_failed',
        t
      )
    ).toBe(
      'The restore failed and your previous files could not all be put back. Restore the safety backup by hand. (custom detail mentioning safety.zip)'
    )
  })

  it('falls back to backups.restoreFailed for unknown or missing error codes', () => {
    expect(backupRestoreErrorMessage(new Error('wrong passphrase'), 'backup_passphrase_invalid', t)).toBe(
      'Failed to restore backup: wrong passphrase'
    )
    expect(backupRestoreErrorMessage(new Error('network error'), undefined, t)).toBe(
      'Failed to restore backup: network error'
    )
  })
})
