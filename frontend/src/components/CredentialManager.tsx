import { Plus, Edit, Trash2, CheckCircle, XCircle, TestTube } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { withServerReason } from '../api/errorBody'
import { useAuth } from '../hooks/useAuth'
import {
  useCredentials,
  useCreateCredential,
  useUpdateCredential,
  useDeleteCredential,
  useTestCredential,
  type DNSProviderCredential,
  type CredentialRequest,
} from '../hooks/useCredentials'
import { filledCredentials } from '../utils/filledCredentials'
import { toast } from '../utils/toast'
import DNSCredentialFields from './DNSCredentialFields'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
  Button,
  Input,
  Label,
  Checkbox,
  EmptyState,
} from './ui'

import type { DNSProvider, DNSProviderTypeInfo } from '../api/dnsProviders'

interface CredentialManagerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  provider: DNSProvider
  providerTypeInfo?: DNSProviderTypeInfo
}

export default function CredentialManager({
  open,
  onOpenChange,
  provider,
  providerTypeInfo,
}: CredentialManagerProps) {
  const { t } = useTranslation()
  const { user } = useAuth()
  // Credential create, edit, delete and test are administrator-only on the server; standard users keep the read view.
  const canManage = user?.role === 'admin'
  const { data: credentials = [], isLoading, refetch } = useCredentials(provider.uuid)
  const deleteMutation = useDeleteCredential()
  const testMutation = useTestCredential()

  const [isFormOpen, setIsFormOpen] = useState(false)
  const [editingCredential, setEditingCredential] = useState<DNSProviderCredential | null>(null)
  const [deleteConfirm, setDeleteConfirm] = useState<string | null>(null)
  const [testingId, setTestingId] = useState<string | null>(null)

  const handleAddCredential = () => {
    setEditingCredential(null)
    setIsFormOpen(true)
  }

  const handleEditCredential = (credential: DNSProviderCredential) => {
    setEditingCredential(credential)
    setIsFormOpen(true)
  }

  const handleDeleteClick = (id: string) => {
    setDeleteConfirm(id)
  }

  const handleDeleteConfirm = async (id: string) => {
    try {
      await deleteMutation.mutateAsync({ providerId: provider.uuid, credentialId: id })
      toast.success(t('credentials.deleteSuccess'))
      setDeleteConfirm(null)
      refetch()
    } catch (error: unknown) {
      toast.error(withServerReason(t('credentials.deleteFailed'), error))
    }
  }

  const handleTestCredential = async (id: string) => {
    setTestingId(id)
    try {
      const result = await testMutation.mutateAsync({
        providerId: provider.uuid,
        credentialId: id,
      })
      if (result.success) {
        toast.success(result.message || t('credentials.testSuccess'))
      } else {
        toast.error(result.error || t('credentials.testFailed'))
      }
      refetch()
    } catch (error: unknown) {
      toast.error(withServerReason(t('credentials.testFailed'), error))
    } finally {
      setTestingId(null)
    }
  }

  const handleFormSuccess = () => {
    toast.success(
      editingCredential
        ? t('credentials.updateSuccess')
        : t('credentials.createSuccess')
    )
    setIsFormOpen(false)
    refetch()
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-5xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {t('credentials.manageCredentials')}: {provider.name}
          </DialogTitle>
        </DialogHeader>

        <div className="space-y-4">
          {/* Add Button (administrators only) */}
          {canManage && (
            <div className="flex justify-between items-center">
              <Button onClick={handleAddCredential} size="sm">
                <Plus className="w-4 h-4 mr-2" />
                {t('credentials.addCredential')}
              </Button>
            </div>
          )}

          {/* Loading State */}
          {isLoading && (
            <div className="text-center py-8 text-muted-foreground">
              {t('common.loading')}
            </div>
          )}

          {/* Empty State */}
          {!isLoading && credentials.length === 0 && (
            <EmptyState
              icon={<CheckCircle className="w-10 h-10" />}
              title={t('credentials.noCredentials')}
              description={t('credentials.noCredentialsDescription')}
              action={canManage ? {
                label: t('credentials.addFirst'),
                onClick: handleAddCredential,
              } : undefined}
            />
          )}

          {/* Credentials Table */}
          {!isLoading && credentials.length > 0 && (
            <div className="border rounded-lg overflow-hidden">
              <table className="w-full">
                <thead className="bg-muted">
                  <tr>
                    <th className="px-4 py-3 text-left text-sm font-medium">
                      {t('credentials.label')}
                    </th>
                    <th className="px-4 py-3 text-left text-sm font-medium">
                      {t('credentials.zones')}
                    </th>
                    <th className="px-4 py-3 text-left text-sm font-medium">
                      {t('credentials.status')}
                    </th>
                    <th className="px-4 py-3 text-right text-sm font-medium">
                      {t('common.actions')}
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {credentials.map((credential) => (
                    <tr key={credential.uuid} className="hover:bg-muted/50">
                      <td className="px-4 py-3">
                        <div className="font-medium">{credential.label}</div>
                        {!credential.enabled && (
                          <span className="text-xs text-muted-foreground">
                            {t('common.disabled')}
                          </span>
                        )}
                      </td>
                      <td className="px-4 py-3 text-sm">
                        {credential.zone_filter === undefined ? (
                          <span className="text-muted-foreground italic" data-testid="credential-zone-hidden">
                            {t('permissions.hiddenForRole')}
                          </span>
                        ) : credential.zone_filter || (
                          <span className="text-muted-foreground italic">
                            {t('credentials.allZones')}
                          </span>
                        )}
                      </td>
                      <td className="px-4 py-3">
                        <div className="flex items-center gap-2">
                          {credential.failure_count > 0 ? (
                            <XCircle className="w-4 h-4 text-destructive" />
                          ) : (
                            <CheckCircle className="w-4 h-4 text-success" />
                          )}
                          <span className="text-sm">
                            {credential.success_count}/{credential.failure_count}
                          </span>
                        </div>
                        {credential.last_used_at && (
                          <div className="text-xs text-muted-foreground">
                            {t('credentials.lastUsed')}:{' '}
                            {new Date(credential.last_used_at).toLocaleString()}
                          </div>
                        )}
                        {credential.last_error && (
                          <div className="text-xs text-destructive mt-1">
                            {credential.last_error}
                          </div>
                        )}
                      </td>
                      <td className="px-4 py-3">
                        {canManage && (
                          <div className="flex justify-end gap-2">
                            <Button
                              size="sm"
                              variant="ghost"
                              aria-label={t('credentials.testNamed', { name: credential.label })}
                              onClick={() => handleTestCredential(credential.uuid)}
                              disabled={testingId === credential.uuid}
                            >
                              <TestTube className="w-4 h-4" />
                            </Button>
                            <Button
                              size="sm"
                              variant="ghost"
                              aria-label={t('credentials.editNamed', { name: credential.label })}
                              onClick={() => handleEditCredential(credential)}
                            >
                              <Edit className="w-4 h-4" />
                            </Button>
                            <Button
                              size="sm"
                              variant="ghost"
                              aria-label={t('credentials.deleteNamed', { name: credential.label })}
                              onClick={() => handleDeleteClick(credential.uuid)}
                              className="text-destructive hover:text-destructive"
                            >
                              <Trash2 className="w-4 h-4" />
                            </Button>
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t('common.close')}
          </Button>
        </DialogFooter>
      </DialogContent>

      {/* Credential Form Dialog */}
      {isFormOpen && (
        <CredentialForm
          onOpenChange={setIsFormOpen}
          providerId={provider.uuid}
          providerTypeInfo={providerTypeInfo}
          credential={editingCredential}
          onSuccess={handleFormSuccess}
        />
      )}

      {/* Delete Confirmation Dialog */}
      {deleteConfirm !== null && (
        <Dialog open={true} onOpenChange={() => setDeleteConfirm(null)}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>{t('credentials.deleteConfirm')}</DialogTitle>
            </DialogHeader>
            <p className="text-sm text-muted-foreground">
              {t('credentials.deleteWarning')}
            </p>
            <DialogFooter>
              <Button variant="outline" onClick={() => setDeleteConfirm(null)}>
                {t('common.cancel')}
              </Button>
              <Button
                variant="danger"
                onClick={() => handleDeleteConfirm(deleteConfirm)}
                disabled={deleteMutation.isPending}
              >
                {t('common.delete')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </Dialog>
  )
}

interface CredentialFormProps {
  onOpenChange: (open: boolean) => void
  providerId: string
  providerTypeInfo?: DNSProviderTypeInfo
  credential: DNSProviderCredential | null
  onSuccess: () => void
}

function CredentialForm({
  onOpenChange,
  providerId,
  providerTypeInfo,
  credential,
  onSuccess,
}: CredentialFormProps) {
  const { t } = useTranslation()
  const createMutation = useCreateCredential()
  const updateMutation = useUpdateCredential()
  const testMutation = useTestCredential()

  // The dialog is mounted fresh on every open (see CredentialManager), so the
  // initial state is the seed: stored values for an edit, defaults for an add.
  const [label, setLabel] = useState(credential?.label ?? '')
  const [zoneFilter, setZoneFilter] = useState(credential?.zone_filter ?? '')
  const [credentials, setCredentials] = useState<Record<string, string>>({}) // Never pre-filled (encrypted)
  const [propagationTimeout, setPropagationTimeout] = useState(String(credential?.propagation_timeout ?? ''))
  const [enabled, setEnabled] = useState(credential?.enabled ?? true)
  const [errors, setErrors] = useState<Record<string, string>>({})

  const validateZoneFilter = (value: string): boolean => {
    if (!value) return true // Empty is valid (catch-all)

    const zones = value.split(',').map((z) => z.trim())
    for (const zone of zones) {
      // Basic domain validation
      // Runs client-side only; ReDoS risk is confined to the user's own browser session
      // eslint-disable-next-line security/detect-unsafe-regex
      if (zone && !/^(\*\.)?[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/.test(zone)) {
        setErrors((prev) => ({
          ...prev,
          zone_filter: t('credentials.invalidZone', { zone }),
        }))
        return false
      }
    }
    setErrors((prev) => {
      const { zone_filter: _, ...rest } = prev
      return rest
    })
    return true
  }

  const handleCredentialChange = (fieldName: string, value: string) => {
    setCredentials((prev) => ({ ...prev, [fieldName]: value }))
  }

  const handleSubmit = async () => {
    // Validate
    if (!label.trim()) {
      setErrors({ label: t('credentials.labelRequired') })
      return
    }

    if (!validateZoneFilter(zoneFilter)) {
      return
    }

    // Check required credential fields
    const missingFields: string[] = []
    for (const field of (providerTypeInfo?.fields ?? [])
      .filter((f) => f.required)) {
        if (!credentials[field.name]) {
          missingFields.push(field.label)
        }
      }

    if (missingFields.length > 0 && !credential) {
      // Only enforce for new credentials
      toast.error(t('credentials.missingFields', { fields: missingFields.join(', ') }))
      return
    }

    const data: CredentialRequest = {
      label: label.trim(),
      zone_filter: zoneFilter.trim(),
      credentials: filledCredentials(credentials),
      propagation_timeout: Number(propagationTimeout), // blank is 0: the server takes the provider's value
      enabled,
    }

    try {
      if (credential) {
        await updateMutation.mutateAsync({
          providerId,
          credentialId: credential.uuid,
          data,
        })
      } else {
        await createMutation.mutateAsync({ providerId, data })
      }
      onSuccess()
    } catch (error: unknown) {
      toast.error(withServerReason(t('credentials.saveFailed'), error))
    }
  }

  const handleTest = async (credentialId: string) => {
    try {
      const result = await testMutation.mutateAsync({
        providerId,
        credentialId,
      })
      if (result.success) {
        toast.success(result.message || t('credentials.testSuccess'))
      } else {
        toast.error(result.error || t('credentials.testFailed'))
      }
    } catch (error: unknown) {
      toast.error(withServerReason(t('credentials.testFailed'), error))
    }
  }

  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {credential
              ? t('credentials.editCredential')
              : t('credentials.addCredential')}
          </DialogTitle>
        </DialogHeader>

        <div className="space-y-4">
          {/* Label */}
          <div>
            <Label htmlFor="label">
              {t('credentials.label')} <span className="text-destructive">*</span>
            </Label>
            <Input
              id="label"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder={t('credentials.labelPlaceholder')}
              error={errors.label}
            />
          </div>

          {/* Zone Filter */}
          <div>
            <Label htmlFor="zone_filter">{t('credentials.zoneFilter')}</Label>
            <Input
              id="zone_filter"
              value={zoneFilter}
              onChange={(e) => {
                setZoneFilter(e.target.value)
                validateZoneFilter(e.target.value)
              }}
              placeholder="example.com, *.staging.example.com"
              error={errors.zone_filter}
            />
            <p className="text-xs text-muted-foreground mt-1">
              {t('credentials.zoneFilterHint')}
            </p>
          </div>

          {/* Credentials Fields */}
          {providerTypeInfo && (
            <DNSCredentialFields
              providerType={providerTypeInfo.type}
              fields={providerTypeInfo.fields}
              values={credentials}
              onChange={handleCredentialChange}
              enforceRequired={!credential}
              placeholder={credential ? t('credentials.leaveBlankToKeep') : undefined}
            />
          )}

          {/* Enabled Checkbox */}
          <div className="flex items-center gap-2">
            <Checkbox
              id="enabled"
              checked={enabled}
              onCheckedChange={(checked) => setEnabled(checked === true)}
            />
            <Label htmlFor="enabled" className="cursor-pointer">
              {t('credentials.enabled')}
            </Label>
          </div>

          {/* Advanced Options */}
          <details className="border rounded-lg p-4">
            <summary className="cursor-pointer font-medium">
              {t('credentials.advancedOptions')}
            </summary>
            <div className="space-y-4 mt-4">
              <div>
                <Label htmlFor="propagation_timeout">
                  {t('dnsProviders.propagationTimeout')}
                </Label>
                <Input
                  id="propagation_timeout"
                  type="number"
                  min="30"
                  max="600"
                  value={propagationTimeout}
                  onChange={(e) => setPropagationTimeout(e.target.value)}
                  helperText={t('credentials.propagationTimeoutHint')}
                />
              </div>
            </div>
          </details>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t('common.cancel')}
          </Button>
          {credential && (
            <Button
              variant="secondary"
              onClick={() => handleTest(credential.uuid)}
              disabled={testMutation.isPending}
            >
              {t('common.test')}
            </Button>
          )}
          <Button
            onClick={handleSubmit}
            disabled={createMutation.isPending || updateMutation.isPending}
          >
            {t('common.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
