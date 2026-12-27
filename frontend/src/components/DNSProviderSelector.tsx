import { Star } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { useDNSProviders, useDNSProviderTypes, type DNSProvider } from '../hooks/useDNSProviders'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Label,
} from './ui'

interface DNSProviderSelectorProps {
  value?: string
  onChange: (providerUuid?: string) => void
  required?: boolean
  disabled?: boolean
  label?: string
  helperText?: string
  error?: string
}

export default function DNSProviderSelector({
  value,
  onChange,
  required = false,
  disabled = false,
  label,
  helperText,
  error,
}: DNSProviderSelectorProps) {
  const { t } = useTranslation()
  const { data: providers = [], isLoading } = useDNSProviders()

  const { data: types = [] } = useDNSProviderTypes()

  // Enabled providers with credentials, and the current one, so a host never seems to have no provider.
  const listedProviders = providers.filter(
    (p) => (p.enabled && p.has_credentials) || p.uuid === value
  )

  /** Why a provider cannot be chosen, or undefined when it can. */
  const unusableReason = (provider: DNSProvider): string | undefined => {
    if (!provider.enabled) return t('common.disabled')
    if (!provider.has_credentials) return t('dnsProviders.unconfigured')
    const type = types.find((info) => info.type === provider.provider_type)
    return type && !type.supports_automatic_certificates ? t('dnsProviders.cannotAutomate') : undefined
  }

  const handleValueChange = (value: string) => {
    if (value === 'none') {
      onChange()
    } else {
      onChange(value)
    }
  }

  return (
    <div className="w-full">
      {label && (
        <Label className="block text-sm font-medium text-content-secondary mb-1.5">
          {label}
          {required && <span className="text-error ml-1">*</span>}
        </Label>
      )}
      <Select
        value={value ?? 'none'}
        onValueChange={handleValueChange}
        disabled={disabled || isLoading}
      >
        <SelectTrigger error={!!error} aria-label={label ?? t('dnsProviders.title')}>
          <SelectValue placeholder={t('dnsProviders.selectProvider')} />
        </SelectTrigger>
        <SelectContent>
          {!required && (
            <SelectItem value="none">
              {t('dnsProviders.noProvider')}
            </SelectItem>
          )}
          {isLoading && (
            <SelectItem value="loading" disabled>
              {t('common.loading')}
            </SelectItem>
          )}
          {!isLoading && listedProviders.length === 0 && (
            <SelectItem value="empty" disabled>
              {t('dnsProviders.noProvidersAvailable')}
            </SelectItem>
          )}
          {listedProviders.map((provider) => {
            const reason = unusableReason(provider)
            return (
              <SelectItem key={provider.uuid} value={provider.uuid} disabled={reason !== undefined}>
                <div className="flex items-center gap-2">
                  {provider.name}
                  {provider.is_default && (
                    <Star className="w-3 h-3 text-yellow-500 fill-yellow-500" />
                  )}
                  <span className="text-content-muted text-xs">
                    ({t(`dnsProviders.types.${provider.provider_type}`, provider.provider_type)})
                  </span>
                  {reason && <span className="text-content-muted text-xs">{reason}</span>}
                </div>
              </SelectItem>
            )
          })}
        </SelectContent>
      </Select>
      {error && (
        <p className="mt-1.5 text-sm text-error" role="alert">
          {error}
        </p>
      )}
      {helperText && !error && (
        <p className="mt-1.5 text-sm text-content-muted">{helperText}</p>
      )}
    </div>
  )
}
