import { useState, type FC } from 'react';
import { useWatch, type Control, type FieldErrors, type UseFormRegister } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

import { useNotificationNetworkSettings } from '../../hooks/useNotificationNetworkSettings';
import {
  appriseAuthProblem,
  appriseEffectiveOrigin,
  isPlainHttpAppriseBaseUrl,
  isValidAppriseBaseUrl,
  isValidAppriseConfigKey,
  isValidAppriseTag,
  type AppriseAuthFormValues,
  type AppriseAuthProblem,
} from './appriseSettings';

import type { NotificationProvider } from '../../api/notifications';

/** Form values for the Apprise fields. `apprise_auth` is form-only and is packed into `token` on submit. */
export type AppriseProviderFormValues = Partial<NotificationProvider> & { apprise_auth?: AppriseAuthFormValues };

const APPRISE_DOCS_URL = 'https://github.com/caronc/apprise-api';

const inputClassName =
  'mt-1 block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm';
const errorTextClassName = 'text-red-500 text-xs';
const helpTextClassName = 'text-xs text-gray-500 mt-1';
const labelClassName = 'block text-sm font-medium text-gray-700 dark:text-gray-300';

interface AppriseProviderFieldsProps {
  register: UseFormRegister<AppriseProviderFormValues>;
  control: Control<AppriseProviderFormValues>;
  errors: FieldErrors<AppriseProviderFormValues>;
  /** The provider being edited. Undefined when creating. */
  initialData?: Partial<NotificationProvider>;
}

/**
 * Apprise-specific fields of the provider form: server URL and config key, then the closed Advanced
 * section (tag, message type, format and Basic Auth). Basic Auth credentials are form-only; the form
 * packs them into `token` on submit.
 */
export const AppriseProviderFields: FC<AppriseProviderFieldsProps> = ({ register, control, errors, initialData }) => {
  const { t } = useTranslation();
  const { data: networkSettings } = useNotificationNetworkSettings();
  const allowPrivateHttp = networkSettings?.allow_private_destinations ?? false;

  const baseUrl = useWatch({ control, name: 'apprise.base_url' });
  const clearChecked = useWatch({ control, name: 'apprise.clear_basic_auth' }) === true;
  const username = useWatch({ control, name: 'apprise_auth.username' }) ?? '';

  // Stored credentials are reused only while the server origin is unchanged. A changed origin needs
  // the credentials entered again, unless they are being removed. A scheme change counts as a change.
  const hasStoredCredentials = Boolean(initialData?.has_token);
  const storedOrigin = appriseEffectiveOrigin(initialData?.apprise?.base_url);
  const originChanged = hasStoredCredentials && storedOrigin !== '' && appriseEffectiveOrigin(baseUrl) !== storedOrigin;
  const credentialsRequired = originChanged && !clearChecked;
  const showStoredHint = hasStoredCredentials && !originChanged;

  // Advanced is closed by default. It opens once when the origin changes, so the re-entry inputs are
  // visible, and the user can still close it afterwards.
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [wasOriginChanged, setWasOriginChanged] = useState(false);
  if (wasOriginChanged !== originChanged) {
    setWasOriginChanged(originChanged);
    if (originChanged) setAdvancedOpen(true);
  }

  const baseUrlError = errors.apprise?.base_url?.message as string | undefined;
  const configKeyError = errors.apprise?.config_key?.message as string | undefined;
  const tagError = errors.apprise?.tag?.message as string | undefined;
  const authError = errors.apprise_auth?.password?.message as string | undefined;

  const baseUrlHelpId = 'provider-apprise-base-url-help';
  const configKeyHelpId = 'provider-apprise-config-key-help';
  const tagHelpId = 'provider-apprise-tag-help';
  const authHelpId = 'provider-apprise-auth-help';

  const authProblemMessage = (problem: AppriseAuthProblem): string => {
    if (problem === 'required') return t('notificationProviders.appriseBasicAuthReenterError');
    if (problem === 'pair') return t('notificationProviders.appriseBasicAuthPairError');
    return t('notificationProviders.appriseBasicAuthInvalid');
  };

  return (
    <div className="space-y-4" data-testid="provider-apprise-fields">
      <p className={helpTextClassName} data-testid="provider-apprise-intro">
        {t('notificationProviders.appriseIntro')}{' '}
        <a href={APPRISE_DOCS_URL} target="_blank" rel="noopener noreferrer" className="text-blue-600 dark:text-blue-400 underline">
          {t('notificationProviders.appriseDocsLink')}
        </a>
      </p>

      <div>
        <label htmlFor="provider-apprise-base-url" className={labelClassName}>
          {t('notificationProviders.appriseBaseUrl')} <span aria-hidden="true">*</span>
        </label>
        <input
          id="provider-apprise-base-url"
          type="text"
          inputMode="url"
          autoComplete="off"
          placeholder="https://apprise.example.com"
          {...register('apprise.base_url', {
            required: t('errors.required') as string,
            validate: (value) => {
              if (isValidAppriseBaseUrl(value, allowPrivateHttp)) return true;
              // Plain http is refused only while the private-network setting is off, so point at that setting.
              const messageKey = isPlainHttpAppriseBaseUrl(value)
                ? 'notificationProviders.providerBaseUrlPrivateNetworkOff'
                : 'notificationProviders.appriseBaseUrlInvalid';
              return t(messageKey) as string;
            },
          })}
          data-testid="provider-apprise-base-url"
          className={inputClassName}
          aria-invalid={baseUrlError ? 'true' : 'false'}
          aria-describedby={baseUrlError ? `${baseUrlHelpId} provider-apprise-base-url-error` : baseUrlHelpId}
        />
        <p id={baseUrlHelpId} className={helpTextClassName}>{t('notificationProviders.appriseBaseUrlHelp')}</p>
        {baseUrlError && (
          <span id="provider-apprise-base-url-error" data-testid="provider-apprise-base-url-error" className={errorTextClassName}>
            {baseUrlError}
          </span>
        )}
      </div>

      <div>
        <label htmlFor="provider-apprise-config-key" className={labelClassName}>
          {t('notificationProviders.appriseConfigKey')} <span aria-hidden="true">*</span>
        </label>
        <input
          id="provider-apprise-config-key"
          type="text"
          autoComplete="off"
          {...register('apprise.config_key', {
            required: t('errors.required') as string,
            validate: (value) => isValidAppriseConfigKey((value ?? '').trim()) || (t('notificationProviders.appriseConfigKeyInvalid') as string),
          })}
          data-testid="provider-apprise-config-key"
          className={inputClassName}
          aria-invalid={configKeyError ? 'true' : 'false'}
          aria-describedby={configKeyError ? `${configKeyHelpId} provider-apprise-config-key-error` : configKeyHelpId}
        />
        <p id={configKeyHelpId} className={helpTextClassName}>{t('notificationProviders.appriseConfigKeyHelp')}</p>
        {configKeyError && (
          <span id="provider-apprise-config-key-error" data-testid="provider-apprise-config-key-error" className={errorTextClassName}>
            {configKeyError}
          </span>
        )}
      </div>

      <details
        className="rounded-md border border-gray-200 dark:border-gray-700 p-3"
        data-testid="provider-apprise-advanced"
        open={advancedOpen}
        onToggle={(event) => setAdvancedOpen(event.currentTarget.open)}
      >
        <summary className="cursor-pointer text-sm font-medium text-gray-700 dark:text-gray-300">
          {t('notificationProviders.appriseAdvanced')}
        </summary>
        <div className="mt-3 space-y-4">
          <div>
            <label htmlFor="provider-apprise-tag" className={labelClassName}>
              {t('notificationProviders.appriseTag')}
            </label>
            <input
              id="provider-apprise-tag"
              type="text"
              autoComplete="off"
              {...register('apprise.tag', {
                validate: (value) => isValidAppriseTag((value ?? '').trim()) || (t('notificationProviders.appriseTagInvalid') as string),
              })}
              data-testid="provider-apprise-tag"
              className={inputClassName}
              aria-invalid={tagError ? 'true' : 'false'}
              aria-describedby={tagError ? `${tagHelpId} provider-apprise-tag-error` : tagHelpId}
            />
            <p id={tagHelpId} className={helpTextClassName}>{t('notificationProviders.appriseTagHelp')}</p>
            {tagError && (
              <span id="provider-apprise-tag-error" data-testid="provider-apprise-tag-error" className={errorTextClassName}>
                {tagError}
              </span>
            )}
          </div>

          <div>
            <label htmlFor="provider-apprise-notify-type" className={labelClassName}>
              {t('notificationProviders.appriseNotifyType')}
            </label>
            <select id="provider-apprise-notify-type" {...register('apprise.notify_type')} data-testid="provider-apprise-notify-type" className={inputClassName}>
              <option value="">{t('notificationProviders.appriseDefaultOption')}</option>
              <option value="info">{t('notificationProviders.appriseNotifyTypeInfo')}</option>
              <option value="success">{t('notificationProviders.appriseNotifyTypeSuccess')}</option>
              <option value="warning">{t('notificationProviders.appriseNotifyTypeWarning')}</option>
              <option value="failure">{t('notificationProviders.appriseNotifyTypeFailure')}</option>
            </select>
          </div>

          <div>
            <label htmlFor="provider-apprise-format" className={labelClassName}>
              {t('notificationProviders.appriseFormat')}
            </label>
            <select id="provider-apprise-format" {...register('apprise.format')} data-testid="provider-apprise-format" className={inputClassName}>
              <option value="">{t('notificationProviders.appriseDefaultOption')}</option>
              <option value="text">{t('notificationProviders.appriseFormatText')}</option>
              <option value="markdown">{t('notificationProviders.appriseFormatMarkdown')}</option>
              <option value="html">{t('notificationProviders.appriseFormatHtml')}</option>
            </select>
          </div>

          <div className="space-y-2">
            <div>
              <label htmlFor="provider-apprise-auth-username" className={labelClassName}>
                {t('notificationProviders.appriseBasicAuthUsername')}
              </label>
              <input
                id="provider-apprise-auth-username"
                type="text"
                autoComplete="off"
                disabled={clearChecked}
                {...register('apprise_auth.username')}
                data-testid="provider-apprise-auth-username"
                className={inputClassName}
                aria-invalid={authError ? 'true' : 'false'}
                aria-describedby={authHelpId}
              />
            </div>

            <div>
              <label htmlFor="provider-apprise-auth-password" className={labelClassName}>
                {t('notificationProviders.appriseBasicAuthPassword')}
              </label>
              <input
                id="provider-apprise-auth-password"
                type="password"
                autoComplete="new-password"
                disabled={clearChecked}
                placeholder={showStoredHint
                  ? t('notificationProviders.gotifyTokenKeepPlaceholder')
                  : t('notificationProviders.appriseBasicAuthPasswordPlaceholder')}
                {...register('apprise_auth.password', {
                  validate: (value) => {
                    if (clearChecked) return true;
                    const problem = appriseAuthProblem({ username, password: value ?? '' }, credentialsRequired);
                    return problem === null ? true : authProblemMessage(problem);
                  },
                })}
                data-testid="provider-apprise-auth-password"
                className={inputClassName}
                aria-invalid={authError ? 'true' : 'false'}
                aria-describedby={authError ? `${authHelpId} provider-apprise-auth-error` : authHelpId}
              />
              <p id={authHelpId} className={helpTextClassName}>{t('notificationProviders.appriseBasicAuthHelp')}</p>
              {authError && (
                <span id="provider-apprise-auth-error" data-testid="provider-apprise-auth-error" className={errorTextClassName}>
                  {authError}
                </span>
              )}
            </div>

            {showStoredHint && (
              <p className="text-xs text-green-600 dark:text-green-400" data-testid="provider-apprise-auth-stored">
                {t('notificationProviders.appriseBasicAuthStored')}
              </p>
            )}

            {originChanged && (
              <p className="text-xs text-amber-600 dark:text-amber-400" data-testid="provider-apprise-auth-reenter-hint">
                {t('notificationProviders.appriseBasicAuthReenterHint')}
              </p>
            )}

            {hasStoredCredentials && (
              <div className="flex items-center">
                <input
                  id="provider-apprise-auth-clear"
                  type="checkbox"
                  {...register('apprise.clear_basic_auth')}
                  data-testid="provider-apprise-auth-clear"
                  className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded"
                />
                <label htmlFor="provider-apprise-auth-clear" className="ml-2 block text-sm text-gray-700 dark:text-gray-300">
                  {t('notificationProviders.appriseBasicAuthClear')}
                </label>
              </div>
            )}
          </div>
        </div>
      </details>
    </div>
  );
};
