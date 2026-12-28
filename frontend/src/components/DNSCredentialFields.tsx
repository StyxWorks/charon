import { useTranslation } from 'react-i18next'

import { Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Textarea } from './ui'

import type { DNSProviderField } from '../api/dnsProviders'

/** The script type's own label and example, which its field definition does not carry. */
const SCRIPT_PATH_FIELD = { name: 'create_script', label: 'Script Path', placeholder: '/scripts/dns-challenge.sh' }

interface DNSCredentialFieldsProps {
  providerType: string
  fields: DNSProviderField[]
  values: Record<string, string>
  onChange: (fieldName: string, value: string) => void
  /** Enforce and mark the fields the type requires. False when saved values stay in use. */
  enforceRequired: boolean
  /** Shown in every blank field instead of the field's own example. */
  placeholder?: string
}

/** The credential inputs of a DNS provider type, shared by the provider form and the zone credential form. */
export default function DNSCredentialFields({
  providerType,
  fields,
  values,
  onChange,
  enforceRequired,
  placeholder,
}: DNSCredentialFieldsProps) {
  const { t } = useTranslation()

  const renderControl = (field: DNSProviderField, id: string, required: boolean) => {
    const value = values[field.name] || ''
    const example = placeholder ?? (field.placeholder || field.default)

    if (field.type === 'select' && field.options) {
      return (
        <Select value={value || field.default || ''} onValueChange={(next) => onChange(field.name, next)}>
          <SelectTrigger id={id}>
            <SelectValue placeholder={example || t('credentials.selectField', { field: field.label })} />
          </SelectTrigger>
          <SelectContent>
            {field.options.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    }

    if (field.type === 'textarea') {
      return (
        <Textarea
          id={id}
          value={value}
          onChange={(e) => onChange(field.name, e.target.value)}
          placeholder={example}
          required={required}
          rows={4}
        />
      )
    }

    const isScriptPath = providerType === 'script' && field.name === SCRIPT_PATH_FIELD.name
    return (
      <Input
        id={id}
        aria-label={isScriptPath ? SCRIPT_PATH_FIELD.label : undefined}
        type={field.type}
        value={value}
        onChange={(e) => onChange(field.name, e.target.value)}
        placeholder={isScriptPath ? (placeholder ?? SCRIPT_PATH_FIELD.placeholder) : example}
        required={required}
      />
    )
  }

  return (
    <>
      {/* The server replaces the saved values as a whole, so a missing optional one is dropped. */}
      {!enforceRequired && fields.length > 0 && (
        <p className="text-sm text-content-muted">{t('credentials.replaceAllHint')}</p>
      )}
      {fields.map((field) => {
        const id = `field-${field.name}`
        const required = field.required && enforceRequired
        return (
          <div key={field.name} className="space-y-1.5">
            <Label htmlFor={id} required={required}>
              {field.label}
            </Label>
            {renderControl(field, id, required)}
            {field.hint && (
              <p id={`hint-${field.name}`} className="text-sm text-content-muted">
                {field.hint}
              </p>
            )}
          </div>
        )
      })}
    </>
  )
}
