import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { isAxiosError } from 'axios';
import { Check, Loader2, X } from 'lucide-react';
import { useEffect, useState, type ChangeEvent, type FC, type ReactNode } from 'react';
import { Controller, useForm, useWatch, type FieldErrors } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';

import { PROVIDER_TYPES_PATH, providerCanRemoveToken, providerUserEntersToken } from '../../api/notificationProviderMeta';
import {
  getExternalTemplates,
  getTemplates,
  previewProvider,
  testProvider,
  type ExternalTemplate,
  type NotificationProvider,
  type NotificationTemplate,
} from '../../api/notifications';
import { MATRIX_ENCRYPTION_QUERY_KEY } from '../../hooks/useMatrixEncryption';
import { findProviderType, useNotificationProviderTypes } from '../../hooks/useNotificationProviderTypes';
import { toast } from '../../utils/toast';
import { Button } from '../ui/Button';
import { AppriseProviderFields } from './AppriseProviderFields';
import { APPRISE_TEMPLATE_PRESETS, BLANK_APPRISE_AUTH, EMPTY_APPRISE_SETTINGS, packAppriseBasicAuth } from './appriseSettings';
import { EmailProviderFields } from './EmailProviderFields';
import { GeneratedProviderFields } from './GeneratedProviderFields';
import {
  buildSettingsRequest,
  groupName,
  initialGroupChoices,
  initialSettingValues,
  previewSettings,
  unchosenKeys,
  type ProviderFormValues,
} from './generatedSettings';
import { GENERIC_TEMPLATE_PRESETS } from './genericTemplates';
import { MatrixEncryptionFields } from './MatrixEncryptionFields';
import { MatrixEncryptionPanel } from './MatrixEncryptionPanel';
import {
  buildEncryptionRequest,
  hasUnsavedSetupChanges,
  initialEncryptionValues,
  type SetupPrompt,
} from './matrixEncryptionSettings';
import { PingletProviderFields } from './PingletProviderFields';
import { EMPTY_PINGLET_SETTINGS, PINGLET_TEMPLATE_PRESETS } from './pingletSettings';

import type { ProviderEncryption } from '../../api/matrixEncryption';
import type { NotificationProviderType } from '../../api/notificationProviderTypes';

const PREFERRED_PROVIDER_TYPE = 'discord';
const SETTING_FIELD_PREFIX = 'settings.';
/** The encryption fields a refused save can name, and the form field that shows each. */
const ENCRYPTION_ERROR_FIELDS = {
  'encryption.allowed_users': 'encryption_form.allowed_users',
  'encryption.acknowledge_plaintext': 'encryption_form.acknowledged',
} as const;

/**
 * Builds the request body for save, test and preview from the form values. Apprise Basic Auth is
 * form-only: it is packed into the token field here, and `apprise_auth` is never sent as its own key.
 */
const buildProviderRequest = (
  data: ProviderFormValues,
  typeInfo: NotificationProviderType,
  storedEncryption?: ProviderEncryption,
): Partial<NotificationProvider> => {
  const { type } = typeInfo;
  const {
    apprise_auth: appriseAuth,
    clear_token: clearToken,
    cleared_settings: _clearedSettings,
    setting_groups: _settingGroups,
    encryption_form: encryptionForm,
    encryption: _savedEncryption,
    ...formValues
  } = data;
  const payload: Partial<NotificationProvider> = { ...formValues, type };
  const enteredToken = type === 'apprise'
    // An empty Basic Auth pair sends no token, which keeps the stored one.
    ? packAppriseBasicAuth(appriseAuth?.username ?? '', appriseAuth?.password ?? '')
    : formValues.gotify_token?.trim();

  delete payload.gotify_token;
  delete payload.token;
  const encryption = type === 'matrix' && encryptionForm ? buildEncryptionRequest(encryptionForm, storedEncryption) : undefined;
  if (encryption) payload.encryption = encryption;
  // Each typed settings object is sent only with its own provider type.
  if (type !== 'pinglet') delete payload.pinglet;
  if (type !== 'apprise') delete payload.apprise;

  if (typeInfo.form === 'generated') {
    delete payload.url;
    const { settings, clear_settings } = buildSettingsRequest(typeInfo, data, data.stored_secrets ?? []);
    return { ...payload, settings, clear_settings };
  }

  delete payload.settings;
  // clear_token only applies to a stored provider of a type that can drop its token. It is never sent with a token.
  if (clearToken === true && formValues.id && providerCanRemoveToken(type)) {
    payload.clear_token = true;
  } else if (enteredToken && providerUserEntersToken(type)) {
    payload.token = enteredToken;
  }
  return payload;
};

/** The setting a refused save names, with the server's message. Undefined when the error names none. */
const settingErrorOf = (error: unknown): { key: string; message: string } | undefined => {
  if (!isAxiosError<{ field?: string }>(error)) return undefined;
  const field = error.response?.data?.field;
  return field?.startsWith(SETTING_FIELD_PREFIX)
    ? { key: field.slice(SETTING_FIELD_PREFIX.length), message: error.message }
    : undefined;
};

/** The encryption field a refused save names, with the server's message. */
const encryptionErrorOf = (error: unknown) => {
  if (!isAxiosError<{ field?: string }>(error)) return undefined;
  const field = error.response?.data?.field;
  const name = Object.entries(ENCRYPTION_ERROR_FIELDS).find(([key]) => key === field)?.[1];
  return name ? { name, message: error.message } : undefined;
};

const defaultProviderValues: ProviderFormValues = {
  enabled: true,
  config: '',
  gotify_token: '',
  clear_token: false,
  pinglet: EMPTY_PINGLET_SETTINGS,
  apprise: EMPTY_APPRISE_SETTINGS,
  apprise_auth: BLANK_APPRISE_AUTH,
  template: 'minimal',
  notify_proxy_hosts: true,
  notify_remote_servers: true,
  notify_domains: true,
  notify_certs: true,
  notify_uptime: true,
  notify_security_waf_blocks: false,
  notify_security_acl_denies: false,
  notify_security_rate_limit_hits: false,
  notify_security_crowdsec_decisions: false,
};

/** Starting form values. Credentials always start blank. */
const initialFormValues = (typeInfo: NotificationProviderType, initialData?: Partial<NotificationProvider>): ProviderFormValues => ({
  ...defaultProviderValues,
  ...initialData,
  type: typeInfo.type,
  gotify_token: '',
  clear_token: false,
  pinglet: { ...EMPTY_PINGLET_SETTINGS, ...initialData?.pinglet },
  apprise: { ...EMPTY_APPRISE_SETTINGS, ...initialData?.apprise },
  apprise_auth: BLANK_APPRISE_AUTH,
  settings: initialSettingValues(typeInfo, initialData),
  setting_groups: initialGroupChoices(typeInfo, initialData),
  cleared_settings: {},
  encryption_form: initialEncryptionValues(initialData?.encryption),
});

/** The starter texts for a type, or undefined when Charon has none that the type accepts. */
const templatePresetsFor = (typeInfo: NotificationProviderType) => {
  if (typeInfo.type === 'apprise') return APPRISE_TEMPLATE_PRESETS;
  if (typeInfo.type === 'pinglet') return PINGLET_TEMPLATE_PRESETS;
  return typeInfo.legacy_detailed ? GENERIC_TEMPLATE_PRESETS : undefined;
};

interface ProviderFormProps {
  /** The provider being edited. Undefined when creating. */
  initialData?: Partial<NotificationProvider>;
  isAdmin: boolean;
  onClose: () => void;
  /** Saves the provider. A rejection is shown by the form, on the setting it names or as a toast. */
  onSubmit: (data: Partial<NotificationProvider>) => Promise<unknown>;
  /** The provider was saved a moment ago and still has to be set up. */
  setupPrompt?: SetupPrompt;
}

const ProviderFormFields: FC<ProviderFormProps & {
  /** The types to choose from. Holds only the provider's own type when editing. */
  types: NotificationProviderType[];
  initialType: NotificationProviderType;
}> = ({ initialData, isAdmin, onClose, onSubmit, setupPrompt, types: currentTypes, initialType: currentInitialType }) => {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  // The descriptions are fixed for as long as the form is open, so a background refetch cannot reset what was typed.
  const [{ types, initialType }] = useState({ types: currentTypes, initialType: currentInitialType });
  const { register, handleSubmit, control, getValues, setValue, setError, setFocus, clearErrors, reset, formState: { errors } } = useForm<ProviderFormValues>({
    defaultValues: initialFormValues(initialType, initialData),
  });

  const [testStatus, setTestStatus] = useState<'idle' | 'success' | 'error'>('idle');
  const [previewContent, setPreviewContent] = useState<string | null>(null);
  const [previewError, setPreviewError] = useState<string | null>(null);

  // Clear transient test/preview output when the edited provider changes. Done during
  // render (guarded by the tracked previous value) rather than in an effect.
  const [syncedInitialData, setSyncedInitialData] = useState(initialData);
  if (syncedInitialData !== initialData) {
    setSyncedInitialData(initialData);
    setTestStatus('idle');
    setPreviewContent(null);
    setPreviewError(null);
  }

  useEffect(() => {
    // Reset form state per open/edit to avoid event checkbox leakage between runs.
    reset(initialFormValues(initialType, initialData));
  }, [initialData, initialType, reset]);

  // A setting with an error is focused after the render that opens the Advanced section around it. An object, so
  // the same setting can be focused again.
  const [settingToFocus, setSettingToFocus] = useState<{ key: string } | null>(null);
  useEffect(() => {
    if (settingToFocus) setFocus(`settings.${settingToFocus.key}`);
  }, [settingToFocus, setFocus]);

  const testMutation = useMutation({
    mutationFn: testProvider,
    onSuccess: () => {
      setTestStatus('success');
      setTimeout(() => setTestStatus('idle'), 3000);
    },
    onError: (err: Error) => {
      setTestStatus('error');
      toast.error(err.message || t('notificationProviders.testFailed'));
      setTimeout(() => setTestStatus('idle'), 3000);
    },
    // The server may prune an expired Web Push subscription during a test, so refresh that list whatever the outcome.
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey: ['webpushSubscriptions'] });
      // A test of an encrypted provider can change its encryption status.
      queryClient.invalidateQueries({ queryKey: [MATRIX_ENCRYPTION_QUERY_KEY] });
    }
  });

  const watchedType = useWatch({ control, name: 'type' });
  const watchedId = useWatch({ control, name: 'id' });
  const template = useWatch({ control, name: 'template' });
  const typeInfo = findProviderType(types, watchedType) ?? initialType;
  const { type } = typeInfo;
  const isEmail = type === 'email';
  const isPinglet = type === 'pinglet';
  const isApprise = type === 'apprise';
  const isNew = !watchedId;
  const encryptionForm = useWatch({ control, name: 'encryption_form' });
  const settings = useWatch({ control, name: 'settings' });
  const clearedSettings = useWatch({ control, name: 'cleared_settings' });
  const storedEncryption = initialData?.encryption;
  const offersEncryption = type === 'matrix' && isAdmin;
  // A preview never uses a saved secret, so it cannot match a send exactly.
  const previewUsesExamples = typeInfo.form === 'generated' && Boolean(initialData?.stored_secrets?.length);

  const handleTest = () => {
    const formData = getValues();
    if (isNew && !isEmail) {
      toast.error(t('notificationProviders.saveBeforeTesting'));
      return;
    }
    testMutation.mutate(buildProviderRequest(formData, typeInfo, storedEncryption));
  };

  const handlePreview = async () => {
    const request = buildProviderRequest(getValues(), typeInfo, storedEncryption);
    if (request.settings) {
      request.settings = previewSettings(typeInfo, request.settings);
    }
    setPreviewContent(null);
    setPreviewError(null);
    try {
      // The provider's own type renders the preview, with a saved template's text when one is selected.
      const res = await previewProvider(request);
      setPreviewContent(res.parsed ? JSON.stringify(res.parsed, null, 2) : res.rendered);
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      setPreviewError(msg || 'Failed to generate preview');
    }
  };

  const { data: builtins } = useQuery({ queryKey: ['notificationTemplates'], queryFn: getTemplates });
  const { data: externalTemplates } = useQuery({ queryKey: ['externalTemplates'], queryFn: getExternalTemplates });
  const selectedSavedTemplate = externalTemplates?.find((t: ExternalTemplate) => t.id === template);

  // Nothing entered for one provider type may reach another, so every type-specific value starts over.
  const handleTypeChange = (event: ChangeEvent<HTMLSelectElement>) => {
    const next = findProviderType(types, event.target.value);
    if (!next) return;
    const blank = initialFormValues(next);
    for (const name of ['settings', 'setting_groups', 'cleared_settings', 'gotify_token', 'clear_token', 'apprise', 'apprise_auth', 'encryption_form'] as const) {
      setValue(name, blank[name], { shouldDirty: false, shouldTouch: false });
    }
    clearErrors('settings');
    // A starter text of the previous type may not be valid for the new one.
    const previousPresets: string[] = Object.values(templatePresetsFor(typeInfo) ?? {});
    if (previousPresets.includes(getValues('config') ?? '')) setValue('config', '');
  };

  const chooseTemplatePreset = (name: 'minimal' | 'detailed') => {
    setValue('template', name);
    const presets = templatePresetsFor(typeInfo);
    if (presets) setValue('config', presets[name]);
  };

  /** The field that shows an error about a setting. An alternative that is not chosen is not on screen. */
  const fieldForSetting = (key: string): string | undefined => {
    if (!typeInfo.settings.some((setting) => setting.key === key)) return undefined;
    const choices = getValues('setting_groups');
    return !unchosenKeys(typeInfo, choices).has(key) ? key : choices?.[groupName(typeInfo.exactly_one.findIndex((group) => group.includes(key)))];
  };

  const save = async (data: ProviderFormValues) => {
    try {
      await onSubmit(buildProviderRequest(data, typeInfo, storedEncryption));
    } catch (err: unknown) {
      const refused = settingErrorOf(err);
      const key = refused && fieldForSetting(refused.key);
      if (refused && key) {
        setError(`settings.${key}`, { type: 'server', message: refused.message });
        setSettingToFocus({ key });
        return;
      }
      const refusedEncryption = offersEncryption ? encryptionErrorOf(err) : undefined;
      if (refusedEncryption) {
        setError(refusedEncryption.name, { type: 'server', message: refusedEncryption.message }, { shouldFocus: true });
        return;
      }
      toast.error(err instanceof Error ? err.message : String(err));
    }
  };

  // The form library focuses the first invalid field, but cannot reach one inside a closed Advanced section.
  const focusInvalidSetting = (invalid: FieldErrors<ProviderFormValues>) => {
    if (invalid.name) return;
    const setting = typeInfo.settings.find(({ key }) => invalid.settings?.[key]);
    if (setting) setSettingToFocus({ key: setting.key });
  };

  return (
    <form onSubmit={handleSubmit(save, focusInvalidSetting)} className="space-y-4" data-testid="provider-form">
      <div>
        <label htmlFor="provider-name" className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('notificationProviders.providerName')} <span aria-hidden="true">*</span></label>
        <input
          id="provider-name"
          {...register('name', { required: t('errors.required') as string })}
          data-testid="provider-name"
          className="mt-1 block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm"
          aria-invalid={errors.name ? 'true' : 'false'}
        />
        {errors.name && <span className="text-red-500 text-xs">{errors.name.message as string}</span>}
      </div>

      <div>
        <label htmlFor="provider-type" className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('common.type')}</label>
        <select
          id="provider-type"
          {...register('type', { onChange: handleTypeChange })}
          data-testid="provider-type"
          disabled={!isNew}
          className="mt-1 block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm"
        >
          {types.map((option) => (
            <option key={option.type} value={option.type}>{option.display_name}</option>
          ))}
        </select>
      </div>

      {typeInfo.form === 'generated' && (
        <GeneratedProviderFields
          key={type}
          type={typeInfo}
          register={register}
          control={control}
          errors={errors}
          initialData={initialData}
        />
      )}

      {offersEncryption && (
        <MatrixEncryptionFields register={register} control={control} errors={errors} stored={storedEncryption} />
      )}

      {offersEncryption && initialData?.id && storedEncryption?.enabled && encryptionForm && (
        <MatrixEncryptionPanel
          providerId={initialData.id}
          hasUnsavedChanges={hasUnsavedSetupChanges(
            { settings, cleared_settings: clearedSettings, encryption_form: encryptionForm },
            initialData,
          )}
          setupPrompt={setupPrompt}
        />
      )}

      {type === 'webpush' && (
        <p className="text-xs text-gray-500" data-testid="webpush-provider-form-note">
          Web Push devices are managed from the Web Push panel above — subscribe or unsubscribe a device there. The settings below control which events this provider dispatches.
        </p>
      )}

      {isEmail && <EmailProviderFields register={register} />}

      {isPinglet && (
        <PingletProviderFields
          register={register}
          control={control}
          errors={errors}
          initialData={initialData}
        />
      )}

      {isApprise && (
        <AppriseProviderFields
          register={register}
          control={control}
          errors={errors}
          initialData={initialData}
        />
      )}

      {typeInfo.supports_templates && (
        <div>
          <label className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('notificationProviders.jsonPayloadTemplate')}</label>
          <div className="flex gap-2 mb-2 mt-1">
            <Button type="button" size="sm" variant={template === 'minimal' ? 'primary' : 'secondary'} onClick={() => chooseTemplatePreset('minimal')}>
              {t('notificationProviders.minimalTemplate')}
            </Button>
            <Button type="button" size="sm" variant={template === 'detailed' ? 'primary' : 'secondary'} onClick={() => chooseTemplatePreset('detailed')}>
              {t('notificationProviders.detailedTemplate')}
            </Button>
            <Button type="button" size="sm" variant={template === 'custom' ? 'primary' : 'secondary'} onClick={() => setValue('template', 'custom')}>
              {t('notificationProviders.customTemplate')}
            </Button>
          </div>
          <div className="mt-2">
            <label htmlFor="provider-template" className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('notificationProviders.template')}</label>
            {/* Controlled so the selection stays on the saved value when the template options load after the form is filled. */}
            <Controller
              name="template"
              control={control}
              render={({ field }) => (
                <select
                  id="provider-template"
                  name={field.name}
                  ref={field.ref}
                  value={field.value}
                  onChange={field.onChange}
                  onBlur={field.onBlur}
                  className="mt-1 block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm"
                >
                  {/* Built-in template options */}
                  {builtins?.map((t: NotificationTemplate) => (
                    <option key={t.id} value={t.id}>{t.name}</option>
                  ))}
                  {/* External saved templates (id values are UUIDs) */}
                  {externalTemplates?.map((t: ExternalTemplate) => (
                    <option key={t.id} value={t.id}>{t.name}</option>
                  ))}
                </select>
              )}
            />
          </div>
          {selectedSavedTemplate ? (
            // A saved template's text is edited on its own, so the custom text box is not shown for it.
            <p className="text-xs text-gray-500 mt-1" data-testid="provider-saved-template-source">
              {t('notificationProviders.savedTemplateTextSource', { name: selectedSavedTemplate.name })}
            </p>
          ) : (
            <>
              <textarea
                {...register('config')}
                data-testid="provider-config"
                rows={8}
                className="mt-1 block w-full font-mono text-xs rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white"
                placeholder='{"text": {{toJSON .Message}}}'
              />
              <p className="text-xs text-gray-500 mt-1">
                {t('notificationProviders.availableVariables')}
              </p>
              {isPinglet && (
                <p className="text-xs text-gray-500 mt-1" data-testid="provider-pinglet-template-help">
                  {t('notificationProviders.pingletTemplateHelp')}
                </p>
              )}
              {isApprise && (
                <p className="text-xs text-gray-500 mt-1" data-testid="provider-apprise-template-help">
                  {t('notificationProviders.appriseTemplateHelp')}
                </p>
              )}
            </>
          )}
          {isApprise && template === 'detailed' && (
            <p className="text-xs text-gray-500 mt-1" data-testid="provider-apprise-detailed-note">
              {t('notificationProviders.appriseDetailedSameAsMinimal')}
            </p>
          )}
          {isPinglet && template === 'detailed' && (
            <p className="text-xs text-amber-600 dark:text-amber-400 mt-1" data-testid="provider-pinglet-detailed-warning">
              {t('notificationProviders.pingletDetailedProWarning')}
            </p>
          )}
        </div>
      )}

      <div className="space-y-2 border-t border-gray-200 dark:border-gray-700 pt-4">
        <h4 className="text-sm font-medium text-gray-900 dark:text-white">{t('notificationProviders.notificationEvents')}</h4>
        <div className="grid grid-cols-2 gap-2">
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_proxy_hosts')} data-testid="notify-proxy-hosts" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.proxyHosts')}</label>
          </div>
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_remote_servers')} data-testid="notify-remote-servers" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.remoteServers')}</label>
          </div>
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_domains')} data-testid="notify-domains" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.domainsNotify')}</label>
          </div>
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_certs')} data-testid="notify-certs" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.certificates')}</label>
          </div>
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_uptime')} data-testid="notify-uptime" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.uptime')}</label>
          </div>
        </div>

        <div className="pt-2">
          <h5 className="text-sm font-medium text-gray-900 dark:text-white">{t('notificationProviders.securityEventSubscriptions')}</h5>
          <p className="text-xs text-gray-500 mt-0.5">{t('notificationProviders.securityEventSubscriptionsHelp')}</p>
        </div>
        <div className="grid grid-cols-1 gap-2">
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_security_waf_blocks')} data-testid="notify-security-waf-blocks" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.wafBlocks')}</label>
          </div>
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_security_acl_denies')} data-testid="notify-security-acl-denies" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.aclDenials')}</label>
          </div>
          <div className="flex items-center">
            <input type="checkbox" {...register('notify_security_rate_limit_hits')} data-testid="notify-security-rate-limit-hits" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.rateLimitHits')}</label>
          </div>
          <div className="flex items-center">
            <input id="notify-security-crowdsec-decisions" type="checkbox" {...register('notify_security_crowdsec_decisions')} data-testid="notify-security-crowdsec-decisions" className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded" />
            <label htmlFor="notify-security-crowdsec-decisions" className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{t('notificationProviders.crowdsecDecisions')}</label>
          </div>
        </div>
      </div>

      <div className="flex items-center">
        <input
          type="checkbox"
          {...register('enabled')}
          data-testid="provider-enabled"
          className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded"
        />
        <label className="ml-2 block text-sm text-gray-900 dark:text-gray-300">{t('common.enabled')}</label>
      </div>

      <div className="flex justify-end gap-2 pt-4">
        <Button variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
        {isAdmin && typeInfo.supports_templates && (
          <Button
            type="button"
            variant="secondary"
            onClick={handlePreview}
            disabled={testMutation.isPending}
            data-testid="provider-preview-btn"
            className="min-w-20"
          >
            {t('notificationProviders.preview')}
          </Button>
        )}
        {isAdmin && (
          <Button
            type="button"
            variant="secondary"
            onClick={handleTest}
            disabled={testMutation.isPending || (isNew && !isEmail)}
            data-testid="provider-test-btn"
            className="min-w-20"
          >
            {testMutation.isPending ? <Loader2 className="w-4 h-4 animate-spin mx-auto" /> :
             testStatus === 'success' ? <Check className="w-4 h-4 text-green-500 mx-auto" /> :
             testStatus === 'error' ? <X className="w-4 h-4 text-red-500 mx-auto" /> :
             t('common.test')}
          </Button>
        )}
        <Button type="submit" data-testid="provider-save-btn">{t('common.save')}</Button>
      </div>
      {previewError && <div className="mt-2 text-sm text-red-600">{t('notificationProviders.previewError')}: {previewError}</div>}
      {previewContent && (
        <div className="mt-2">
          <label className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('notificationProviders.previewResult')}</label>
          <pre className="mt-1 p-2 bg-gray-50 dark:bg-gray-800 rounded text-xs overflow-auto whitespace-pre-wrap">{previewContent}</pre>
          {previewUsesExamples && (
            <p className="text-xs text-gray-500 mt-1" data-testid="provider-preview-examples-note">
              {t('notificationProviders.previewUsesExamples')}
            </p>
          )}
        </div>
      )}
    </form>
  );
};

/**
 * Adds or edits a notification provider. The fields come from the provider type: drawn from the description the
 * server returns, or one of the four types with fields of their own.
 */
export const ProviderForm: FC<ProviderFormProps> = (props) => {
  const { t } = useTranslation();
  const { data: allTypes, isError } = useNotificationProviderTypes();
  const { initialData, onClose } = props;

  const showMessage = (message: ReactNode, testId: string) => (
    <div className="space-y-4" data-testid={testId}>
      <p className="text-sm text-gray-700 dark:text-gray-300">{message}</p>
      <Button variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
    </div>
  );

  if (!allTypes) {
    return isError
      ? showMessage(t('notificationProviders.typesLoadFailed'), 'provider-types-error')
      : showMessage(t('common.loading'), 'provider-types-loading');
  }

  // Web Push is set up once, in its own card, so it is never a choice here.
  const offered = allTypes.filter((candidate) => candidate.enabled && candidate.type !== 'webpush');
  const initialType = initialData
    ? findProviderType(allTypes, initialData.type)
    : findProviderType(offered, PREFERRED_PROVIDER_TYPE) ?? offered[0];

  if (!initialType) {
    return initialData
      ? showMessage(t('notificationProviders.unknownType'), 'provider-type-unknown')
      : showMessage(
        <>
          {t('notificationProviders.noTypesEnabled')}{' '}
          <Link to={PROVIDER_TYPES_PATH} className="text-blue-600 dark:text-blue-400 underline">
            {t('notificationProviders.manageProviderTypes')}
          </Link>
        </>,
        'provider-types-none',
      );
  }

  return <ProviderFormFields {...props} types={initialData ? [initialType] : offered} initialType={initialType} />;
};
