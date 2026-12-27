import { useTranslation } from 'react-i18next';

import { providerUrlPlaceholder } from '../../api/notificationProviderMeta';

import type { ProviderFormValues } from './generatedSettings';
import type { FC } from 'react';
import type { UseFormRegister } from 'react-hook-form';

/** The fields of an email provider: its recipients, which travel in `url`. The SMTP server is set elsewhere. */
export const EmailProviderFields: FC<{ register: UseFormRegister<ProviderFormValues> }> = ({ register }) => {
  const { t } = useTranslation();

  return (
    <>
      <div>
        <label htmlFor="provider-url" className="block text-sm font-medium text-gray-700 dark:text-gray-300">
          {t('notificationProviders.recipients')}
        </label>
        <p id="email-recipients-help" className="text-xs text-gray-500 mt-0.5">
          {t('notificationProviders.recipientsHelp')}
        </p>
        <input
          id="provider-url"
          {...register('url')}
          data-testid="provider-url"
          placeholder={providerUrlPlaceholder('email')}
          className="mt-1 block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm"
          aria-invalid="false"
          aria-describedby="email-recipients-help"
        />
      </div>

      <div role="note" className="rounded-md bg-blue-50 dark:bg-blue-900/20 border border-blue-200 dark:border-blue-800 p-3">
        <p className="text-sm text-blue-800 dark:text-blue-200">
          {t('notificationProviders.emailSmtpNotice')}
        </p>
      </div>
    </>
  );
};
