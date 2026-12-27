import { ChevronDown, ChevronUp, ExternalLink, CheckCircle, XCircle, Settings } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { serverErrorText } from '../api/errorBody'
import { useEnableMultiCredentials } from '../hooks/useCredentials'
import { useDNSProviderTypes, useDNSProviderMutations, type DNSProvider } from '../hooks/useDNSProviders'
import { filledCredentials } from '../utils/filledCredentials'
import CredentialManager from './CredentialManager'
import DNSCredentialFields from './DNSCredentialFields'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
  Button,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Checkbox,
  Alert,
} from './ui'

import type { DNSProviderRequest, UpdateDNSProviderRequest } from '../api/dnsProviders'

interface DNSProviderFormProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  provider?: DNSProvider | null
  onSuccess: () => void
}

export default function DNSProviderForm({
  open,
  onOpenChange,
  provider = null,
  onSuccess,
}: DNSProviderFormProps) {
  const { t } = useTranslation()
  const {
    data: providerTypes,
    isLoading: typesLoading,
    isError: typesFailed,
    refetch: refetchTypes,
  } = useDNSProviderTypes()
  const { createMutation, updateMutation, testCredentialsMutation } = useDNSProviderMutations()
  const enableMultiCredsMutation = useEnableMultiCredentials()

  // Initial values mirror the seeding applied when the dialog opens for a provider.
  const [name, setName] = useState(provider?.name ?? '')
  const [providerType, setProviderType] = useState<string>(provider?.provider_type ?? '')
  const [credentials, setCredentials] = useState<Record<string, string>>({}) // Never pre-filled (encrypted)
  // Blank lets the server choose the recommended value.
  const [propagationTimeout, setPropagationTimeout] = useState(String(provider?.propagation_timeout ?? ''))
  const [isDefault, setIsDefault] = useState(provider?.is_default ?? false)
  // The checkbox, and the mode the server has stored. They differ after the box is cleared and before the save.
  const [useMultiCredentials, setUseMultiCredentials] = useState(provider?.use_multi_credentials ?? false)
  const [multiCredentialsStored, setMultiCredentialsStored] = useState(provider?.use_multi_credentials ?? false)
  const [confirmingEnable, setConfirmingEnable] = useState(false)
  const [showAdvanced, setShowAdvanced] = useState(false)
  const [showCredentialManager, setShowCredentialManager] = useState(false)
  const [testResult, setTestResult] = useState<{ success: boolean; message: string } | null>(null)
  const [saveError, setSaveError] = useState<string | null>(null)

  const seedForm = (source: DNSProvider | null) => {
    setName(source?.name ?? '')
    setProviderType(source?.provider_type ?? '')
    setCredentials({})
    setPropagationTimeout(String(source?.propagation_timeout ?? ''))
    setIsDefault(source?.is_default ?? false)
    setUseMultiCredentials(source?.use_multi_credentials ?? false)
    setMultiCredentialsStored(source?.use_multi_credentials ?? false)
    setConfirmingEnable(false)
    setShowAdvanced(false)
    setShowCredentialManager(false)
    setTestResult(null)
    setSaveError(null)
  }

  // Re-seed when the dialog opens or closes, or the provider changes (adjust-during-render,
  // replacing the former effect).
  const [seededFor, setSeededFor] = useState({ open, provider })
  if (seededFor.open !== open || seededFor.provider !== provider) {
    setSeededFor({ open, provider })
    seedForm(provider)
  }

  const selectedProviderInfo = providerTypes?.find((pt) => pt.type === providerType)
  const isSubmitting = createMutation.isPending || updateMutation.isPending
  const isTesting = testCredentialsMutation.isPending
  const isEnabling = enableMultiCredsMutation.isPending

  const credentialsToSend = filledCredentials(credentials)

  const handleOpenChange = (next: boolean) => {
    // Stay open while a save runs, so its result is always seen.
    if (!next && (isSubmitting || isEnabling)) return
    onOpenChange(next)
  }

  const handleTypeChange = (type: string) => {
    setProviderType(type)
    // Values of a field the new type does not show must not be sent.
    setCredentials({})
    setTestResult(null)
    setSaveError(null)
  }

  const handleCredentialChange = (fieldName: string, value: string) => {
    setCredentials((prev) => ({ ...prev, [fieldName]: value }))
  }

  const handleTestConnection = async () => {
    const data: DNSProviderRequest = {
      name,
      provider_type: providerType as DNSProviderRequest['provider_type'],
      credentials: credentialsToSend,
    }

    try {
      const result = await testCredentialsMutation.mutateAsync(data)
      setTestResult({
        success: result.success,
        message: result.message || result.error || t('dnsProviders.testSuccess'),
      })
    } catch (error: unknown) {
      setTestResult({ success: false, message: serverErrorText(error) ?? t('dnsProviders.testFailed') })
    }
  }

  /** Checks the box and hides the provider's own credentials, dropping what was typed there. */
  const showMultiCredentialMode = () => {
    setUseMultiCredentials(true)
    setCredentials({})
    setTestResult(null)
  }

  const enableMultiCredentials = async (providerId: string) => {
    setConfirmingEnable(false)
    setSaveError(null)
    try {
      await enableMultiCredsMutation.mutateAsync(providerId)
      setMultiCredentialsStored(true)
      showMultiCredentialMode()
    } catch (error: unknown) {
      setSaveError(serverErrorText(error) ?? t('credentials.enableFailed'))
    }
  }

  /** Turning the mode on is saved at once. Turning it off is saved with the form (GitHub #2497). */
  const handleMultiCredentialsChange = (source: DNSProvider, checked: boolean) => {
    if (!checked) {
      setUseMultiCredentials(false)
    } else if (multiCredentialsStored) {
      showMultiCredentialMode()
    } else if (source.zone_credential_count > 0) {
      setConfirmingEnable(true)
    } else {
      void enableMultiCredentials(source.uuid)
    }
  }

  const saveProvider = () => {
    const settings = {
      name,
      propagation_timeout: Number(propagationTimeout), // blank is 0
      is_default: isDefault,
    }
    if (!provider) {
      return createMutation.mutateAsync({
        ...settings,
        provider_type: providerType as DNSProviderRequest['provider_type'],
        credentials: credentialsToSend,
      })
    }
    const data: UpdateDNSProviderRequest = settings
    if (!useMultiCredentials) {
      if (Object.keys(credentialsToSend).length > 0) data.credentials = credentialsToSend
      if (multiCredentialsStored) data.use_multi_credentials = false
    }
    return updateMutation.mutateAsync({ id: provider.uuid, data })
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setTestResult(null)
    setSaveError(null)

    try {
      await saveProvider()
    } catch (error: unknown) {
      setSaveError(serverErrorText(error) ?? t('dnsProviders.saveFailed'))
      return
    }
    onSuccess()
    onOpenChange(false)
    seedForm(null)
  }

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {provider ? t('dnsProviders.editProvider') : t('dnsProviders.addProvider')}
          </DialogTitle>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="space-y-4 py-4">
          {/* Provider Type */}
          <div>
            <Label htmlFor="provider-type">{t('dnsProviders.providerType')}</Label>
            <Select
              value={providerType}
              onValueChange={handleTypeChange}
              disabled={!!provider || isTesting} // Can't change type when editing
            >
              <SelectTrigger id="provider-type" aria-label={t('dnsProviders.providerType')}>
                <SelectValue placeholder={t('dnsProviders.selectProviderType')} />
              </SelectTrigger>
              <SelectContent>
                {typesLoading ? (
                  <SelectItem value="loading" disabled>
                    {t('common.loading')}
                  </SelectItem>
                ) : (
                  providerTypes?.map((type) => (
                    <SelectItem key={type.type} value={type.type}>
                      {type.name}
                    </SelectItem>
                  ))
                )}
                {/* Name the type of a saved provider when the server did not list it. */}
                {provider && !selectedProviderInfo && (
                  <SelectItem value={provider.provider_type}>
                    {t(`dnsProviders.types.${provider.provider_type}`, provider.provider_type)}
                  </SelectItem>
                )}
              </SelectContent>
            </Select>
          </div>

          {typesFailed && !providerTypes && (
            <Alert variant="error" role="status">
              <p>{t('dnsProviders.typesLoadFailed')}</p>
              <Button type="button" variant="secondary" size="sm" className="mt-2" onClick={() => void refetchTypes()}>
                {t('dnsProviders.retry')}
              </Button>
            </Alert>
          )}

          {selectedProviderInfo && !selectedProviderInfo.supports_automatic_certificates && (
            <Alert variant="warning" role="note">
              {t('dnsProviders.noAutomationNotice')}
            </Alert>
          )}

          {/* Provider Name */}
          <Input
            id="provider-name"
            label={t('dnsProviders.providerName')}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t('dnsProviders.providerNamePlaceholder')}
            required
            aria-label={t('dnsProviders.providerName')}
          />

          {/* Dynamic Credential Fields */}
          {selectedProviderInfo && (
            <>
              {/* Multi-credential mode never uses the provider's own credentials (GitHub #2499). */}
              {!useMultiCredentials && (
                <>
                  <div className="space-y-3 border-t pt-4">
                    <div className="flex items-center justify-between">
                      <Label className="text-base" data-testid="credentials-section">{t('dnsProviders.credentials')}</Label>
                      {selectedProviderInfo.documentation_url && (
                        <a
                          href={selectedProviderInfo.documentation_url}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="text-sm text-brand-500 hover:text-brand-600 flex items-center gap-1"
                        >
                          {t('dnsProviders.viewDocs')}
                          <ExternalLink className="w-3 h-3" />
                        </a>
                      )}
                    </div>

                    {multiCredentialsStored && (
                      <p className="text-sm text-content-muted">{t('credentials.keepCredentialsHint')}</p>
                    )}

                    <DNSCredentialFields
                      providerType={providerType}
                      fields={selectedProviderInfo.fields}
                      values={credentials}
                      onChange={handleCredentialChange}
                      enforceRequired={!provider}
                    />
                  </div>

                  {/* Test Connection */}
                  <div className="space-y-2">
                    <Button
                      type="button"
                      variant="secondary"
                      onClick={handleTestConnection}
                      isLoading={isTesting}
                      disabled={!providerType || !name}
                      className="w-full"
                    >
                      {t('dnsProviders.testConnection')}
                    </Button>

                    {testResult && (
                      <Alert variant={testResult.success ? 'success' : 'error'} role="status">
                        <div className="flex items-start gap-2">
                          {testResult.success ? (
                            <CheckCircle className="w-4 h-4 mt-0.5" />
                          ) : (
                            <XCircle className="w-4 h-4 mt-0.5" />
                          )}
                          <div>
                            <p className="font-medium">
                              {testResult.success
                                ? t('dnsProviders.testSuccess')
                                : t('dnsProviders.testFailed')}
                            </p>
                            <p className="text-sm mt-1">{testResult.message}</p>
                          </div>
                        </div>
                      </Alert>
                    )}
                  </div>
                </>
              )}

              {/* Multi-Credential Mode (only when editing) */}
              {provider && (
                <div className="border-t pt-4 space-y-3">
                  <div className="flex items-center justify-between">
                    <div className="flex items-center gap-2">
                      <Checkbox
                        id="use-multi-credentials"
                        checked={useMultiCredentials}
                        onCheckedChange={(checked) => handleMultiCredentialsChange(provider, checked === true)}
                        disabled={isEnabling || isTesting || isSubmitting}
                      />
                      <Label htmlFor="use-multi-credentials" className="cursor-pointer">
                        {t('credentials.useMultiCredentials')}
                      </Label>
                    </div>
                    {useMultiCredentials && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => setShowCredentialManager(true)}
                      >
                        <Settings className="w-4 h-4 mr-2" />
                        {t('credentials.manageCredentials')}
                      </Button>
                    )}
                  </div>
                  {useMultiCredentials && (
                    <Alert variant="info" role="note">
                      {t('credentials.multiCredentialInfo')}
                    </Alert>
                  )}
                  {multiCredentialsStored && !useMultiCredentials && (
                    <Alert variant="warning" role="note">
                      {t('credentials.disableWarning')}
                    </Alert>
                  )}
                </div>
              )}
            </>
          )}

          {/* Advanced Settings */}
          <div className="border-t pt-4">
            <button
              type="button"
              onClick={() => setShowAdvanced(!showAdvanced)}
              className="flex items-center gap-2 text-sm font-medium text-content-secondary hover:text-content-primary transition-colors"
            >
              {showAdvanced ? (
                <ChevronUp className="w-4 h-4" />
              ) : (
                <ChevronDown className="w-4 h-4" />
              )}
              {t('dnsProviders.advancedSettings')}
            </button>

            {showAdvanced && (
              <div className="mt-4 space-y-3">
                <Input
                  id="propagation-timeout"
                  label={t('dnsProviders.propagationTimeout')}
                  type="number"
                  value={propagationTimeout}
                  onChange={(e) => setPropagationTimeout(e.target.value)}
                  helperText={t('dnsProviders.propagationTimeoutHint')}
                  min={30}
                  max={600}
                />
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="is-default"
                    checked={isDefault}
                    onCheckedChange={(checked) => setIsDefault(checked as boolean)}
                  />
                  <Label htmlFor="is-default" className="cursor-pointer">
                    {t('dnsProviders.setAsDefault')}
                  </Label>
                </div>
              </div>
            )}
          </div>

          {saveError && <Alert variant="error">{saveError}</Alert>}

          {/* Form Actions */}
          <DialogFooter className="pt-4">
            <Button
              type="button"
              variant="secondary"
              onClick={() => handleOpenChange(false)}
              disabled={isSubmitting}
            >
              {t('common.cancel')}
            </Button>
            <Button type="submit" isLoading={isSubmitting} disabled={!providerType || !name || isEnabling}>
              {provider ? t('common.update') : t('common.create')}
            </Button>
          </DialogFooter>
        </form>

        {/* Turning the mode on uses kept zone credentials at once, so ask first (GitHub #2497). */}
        {provider && (
          <Dialog open={confirmingEnable} onOpenChange={setConfirmingEnable}>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>{t('credentials.enableWarningTitle')}</DialogTitle>
                <DialogDescription>{t('credentials.enableWarning')}</DialogDescription>
              </DialogHeader>
              <DialogFooter>
                <Button type="button" variant="secondary" onClick={() => setConfirmingEnable(false)}>
                  {t('common.cancel')}
                </Button>
                <Button type="button" onClick={() => void enableMultiCredentials(provider.uuid)}>
                  {t('credentials.enableConfirm')}
                </Button>
              </DialogFooter>
            </DialogContent>
          </Dialog>
        )}

        {/* Credential Manager Modal */}
        {provider && showCredentialManager && (
          <CredentialManager
            open={showCredentialManager}
            onOpenChange={setShowCredentialManager}
            provider={provider}
            providerTypeInfo={selectedProviderInfo}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}
