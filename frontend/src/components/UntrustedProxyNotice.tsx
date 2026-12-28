import { AlertTriangle, Info } from 'lucide-react'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert } from './ui/Alert'
import { Button } from './ui/Button'

import type { DetectedProxy } from '../api/security'

interface UntrustedProxyNoticeProps {
  proxy: DetectedProxy
  /** True while the list is being saved, or when the list being edited already has the address. */
  addDisabled: boolean
  /** Puts the address in the list being edited. It must not save. */
  onAdd: (address: string) => void
}

/**
 * Names an untrusted address that sends Charon forwarded requests. Only one classed as a proxy can be added, with the
 * consequence stated beside the button. A gateway, or an address that cannot be classed, is reported only.
 */
export function UntrustedProxyNotice({ proxy, addDisabled, onAdd }: UntrustedProxyNoticeProps) {
  const { t } = useTranslation()
  const detailsId = useId()
  const { address, attached, kind } = proxy

  if (kind !== 'proxy') {
    return (
      <Alert role="note" variant="info" icon={Info}>
        {kind === 'gateway'
          ? t('security.trustedProxies.detectedGateway', { address })
          : t('security.trustedProxies.detectedUnknown', { address })}
      </Alert>
    )
  }

  // Presentational, not a note or a live alert: it holds a control that belongs to the card itself.
  return (
    <Alert role="presentation" variant="warning" icon={AlertTriangle}>
      <div className="space-y-2">
        <div id={detailsId} className="space-y-1">
          <p>{t('security.trustedProxies.detectedProxy', { address })}</p>
          <p>{t('security.trustedProxies.addConsequence', { address })}</p>
          {!attached && <p>{t('security.trustedProxies.detectedNotAttached')}</p>}
        </div>
        <Button
          type="button"
          variant="secondary"
          size="sm"
          disabled={addDisabled}
          aria-describedby={detailsId}
          onClick={() => onAdd(address)}
        >
          {t('security.trustedProxies.addToList')}
        </Button>
      </div>
    </Alert>
  )
}
