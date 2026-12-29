import { useId, useState, type FC } from 'react';
import { Controller, useWatch, type Control, type FieldErrors, type UseFormRegister } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

import { MATRIX_ENCRYPTION_DOCS_URL } from '../../constants/docs';
import { Button } from '../ui/Button';
import { Checkbox } from '../ui/Checkbox';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/Dialog';
import { Textarea } from '../ui/Textarea';
import {
  isMatrixUserId,
  MAX_ALLOWED_USERS,
  needsPlaintextAcknowledgement,
  parseAllowedUsers,
} from './matrixEncryptionSettings';

import type { ProviderEncryption } from '../../api/matrixEncryption';
import type { ProviderFormValues } from './generatedSettings';

const radioClassName = 'h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300';
const labelClassName = 'block text-sm font-medium text-gray-700 dark:text-gray-300';
const optionClassName = 'ml-2 block text-sm text-gray-700 dark:text-gray-300';
const helpClassName = 'text-xs text-gray-500 mt-1';
const errorClassName = 'text-xs text-red-500 mt-1';

interface MatrixEncryptionFieldsProps {
  register: UseFormRegister<ProviderFormValues>;
  control: Control<ProviderFormValues>;
  errors: FieldErrors<ProviderFormValues>;
  /** The saved settings of the provider being edited. */
  stored?: ProviderEncryption;
}

/** The encryption choices of a Matrix provider. */
export const MatrixEncryptionFields: FC<MatrixEncryptionFieldsProps> = ({ register, control, errors, stored }) => {
  const { t } = useTranslation();
  const id = useId();
  const values = useWatch({ control, name: 'encryption_form' });
  const [confirmingOff, setConfirmingOff] = useState(false);
  const fieldErrors = errors.encryption_form;
  const isPlain = values?.on_failure === 'plain';
  const needsAcknowledgement = Boolean(values) && needsPlaintextAcknowledgement({ ...values!, enabled: true }, stored);

  const validateAllowedUsers = (text: string | undefined, form: ProviderFormValues): string | true => {
    if (!form.encryption_form?.enabled) return true;
    const users = parseAllowedUsers(text ?? '');
    if (users.length === 0) return t('notificationProviders.encryption.allowedUsersRequired');
    if (users.length > MAX_ALLOWED_USERS) return t('notificationProviders.encryption.allowedUsersTooMany');
    const invalid = users.find((user) => !isMatrixUserId(user));
    return invalid ? t('notificationProviders.encryption.allowedUsersInvalid', { user: invalid }) : true;
  };

  const validateAcknowledgement = (acknowledged: boolean | undefined, form: ProviderFormValues): string | true => {
    if (!form.encryption_form || !needsPlaintextAcknowledgement(form.encryption_form, stored)) return true;
    return acknowledged ? true : t('notificationProviders.encryption.acknowledgeRequired');
  };

  return (
    <div className="space-y-3 border-t border-gray-200 dark:border-gray-700 pt-4">
      <Controller
        name="encryption_form.enabled"
        control={control}
        render={({ field }) => (
          <>
            <div className="flex items-center">
              <Checkbox
                id={`${id}-enabled`}
                ref={field.ref}
                checked={Boolean(field.value)}
                aria-describedby={`${id}-before`}
                onCheckedChange={(checked) => {
                  if (checked !== true && stored?.enabled) setConfirmingOff(true);
                  else field.onChange(checked === true);
                }}
              />
              <label htmlFor={`${id}-enabled`} className={optionClassName}>
                {t('notificationProviders.encryption.enable')}
              </label>
            </div>

            <Dialog open={confirmingOff} onOpenChange={setConfirmingOff}>
              <DialogContent showCloseButton={false}>
                <DialogHeader>
                  <DialogTitle>{t('notificationProviders.encryption.turnOffTitle')}</DialogTitle>
                  <p className="text-sm text-content-secondary">{t('notificationProviders.encryption.turnOffMessage')}</p>
                </DialogHeader>
                <DialogFooter>
                  <Button type="button" variant="secondary" onClick={() => setConfirmingOff(false)}>
                    {t('common.cancel')}
                  </Button>
                  <Button
                    type="button"
                    variant="danger"
                    onClick={() => {
                      field.onChange(false);
                      setConfirmingOff(false);
                    }}
                  >
                    {t('notificationProviders.encryption.turnOffConfirm')}
                  </Button>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          </>
        )}
      />
      <p id={`${id}-before`} className={helpClassName}>
        {t('notificationProviders.encryption.beforeYouStart')}{' '}
        <a href={MATRIX_ENCRYPTION_DOCS_URL} target="_blank" rel="noopener noreferrer" className="text-blue-600 dark:text-blue-400 underline">
          {t('notificationProviders.encryption.howToPrepare')}
        </a>
      </p>

      {values?.enabled && (
        <>
          <div>
            <label htmlFor={`${id}-users`} className={labelClassName}>
              {t('notificationProviders.encryption.allowedUsers')} <span aria-hidden="true">*</span>
            </label>
            <Textarea
              id={`${id}-users`}
              {...register('encryption_form.allowed_users', { validate: validateAllowedUsers })}
              rows={3}
              autoComplete="off"
              placeholder="@alice:example.org"
              error={Boolean(fieldErrors?.allowed_users)}
              aria-required="true"
              aria-invalid={Boolean(fieldErrors?.allowed_users)}
              aria-describedby={`${id}-users-help${fieldErrors?.allowed_users ? ` ${id}-users-error` : ''}`}
              className="mt-1"
            />
            <p id={`${id}-users-help`} className={helpClassName}>{t('notificationProviders.encryption.allowedUsersHelp')}</p>
            {fieldErrors?.allowed_users && (
              <p id={`${id}-users-error`} role="alert" className={errorClassName}>{fieldErrors.allowed_users.message}</p>
            )}
          </div>

          <fieldset className="space-y-2" aria-describedby={isPlain ? `${id}-warning` : undefined}>
            <legend className={labelClassName}>{t('notificationProviders.encryption.onFailure')}</legend>
            {([
              ['skip', t('notificationProviders.encryption.onFailureSkip')],
              ['notice', t('notificationProviders.encryption.onFailureNotice')],
              ['plain', t('notificationProviders.encryption.onFailurePlain')],
            ] as const).map(([mode, label]) => (
              <div key={mode} className="flex items-center">
                <input id={`${id}-${mode}`} type="radio" value={mode} {...register('encryption_form.on_failure')} className={radioClassName} />
                <label htmlFor={`${id}-${mode}`} className={optionClassName}>{label}</label>
              </div>
            ))}
            {isPlain && (
              <div className="pl-6 space-y-2">
                <p id={`${id}-warning`} className="text-xs text-amber-600 dark:text-amber-400">
                  {t('notificationProviders.encryption.plainWarning')}
                </p>
                {needsAcknowledgement && (
                  <div className="flex items-center">
                    <input
                      id={`${id}-acknowledge`}
                      type="checkbox"
                      {...register('encryption_form.acknowledged', { validate: validateAcknowledgement })}
                      aria-invalid={Boolean(fieldErrors?.acknowledged)}
                      aria-describedby={`${id}-warning`}
                      className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded"
                    />
                    <label htmlFor={`${id}-acknowledge`} className={optionClassName}>
                      {t('notificationProviders.encryption.acknowledge')}
                    </label>
                  </div>
                )}
                {fieldErrors?.acknowledged && (
                  <p role="alert" className={errorClassName}>{fieldErrors.acknowledged.message}</p>
                )}
              </div>
            )}
          </fieldset>
        </>
      )}
    </div>
  );
};
