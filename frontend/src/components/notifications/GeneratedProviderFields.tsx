import { useState, type FC } from 'react';
import { useWatch, type Control, type FieldErrors, type UseFormRegister } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

import { Input } from '../ui/Input';
import {
  groupName,
  isBlankSetting,
  isAddressWithScheme,
  isWholeNumber,
  serverChanged,
  settingLabel,
  unchosenKeys,
  type ProviderFormValues,
} from './generatedSettings';

import type { NotificationProviderType, ProviderSetting } from '../../api/notificationProviderTypes';
import type { NotificationProvider, ProviderSettingValue } from '../../api/notifications';

const controlClassName =
  'block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm';
const labelClassName = 'block text-sm font-medium text-gray-700 dark:text-gray-300';
const helpTextClassName = 'text-xs text-gray-500 mt-1';
const errorTextClassName = 'text-red-500 text-xs';
const checkboxClassName = 'h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded';

interface SettingFieldProps {
  setting: ProviderSetting;
  label: string;
  register: UseFormRegister<ProviderFormValues>;
  /** What the control holds now. */
  value: ProviderSettingValue | undefined;
  errorMessage?: string;
  /** A value is saved on the server. It is never shown. */
  stored: boolean;
  /** The server must have a value, saved or entered. */
  needed: boolean;
  /** The saved value will not be kept, because the provider now points to another server. */
  reenter: boolean;
  removable: boolean;
  removed: boolean;
}

/** One setting of a generated form: label, control, help, and what is known about its saved value. */
const SettingField: FC<SettingFieldProps> = ({
  setting,
  label,
  register,
  value,
  errorMessage,
  stored,
  needed,
  reenter,
  removable,
  removed,
}) => {
  const { t } = useTranslation();
  const id = `provider-setting-${setting.key}`;
  const defaultLabel = setting.choices.find((choice) => choice.value === setting.default)?.label ?? setting.default;
  const showDefault = setting.default !== '' && setting.type !== 'bool' && isBlankSetting(value);

  const notes = [
    { suffix: 'help', shown: setting.help !== '', text: setting.help, className: helpTextClassName },
    { suffix: 'list-help', shown: setting.type === 'list', text: t('notificationProviders.settingListHelp'), className: helpTextClassName },
    { suffix: 'default', shown: showDefault, text: t('notificationProviders.settingDefault', { value: defaultLabel }), className: helpTextClassName },
    { suffix: 'stored', shown: stored && !removed && !reenter, text: t('notificationProviders.settingStored'), className: 'text-xs text-green-600 dark:text-green-400 mt-1' },
    { suffix: 'reenter-hint', shown: reenter, text: t('notificationProviders.settingReenterHint'), className: 'text-xs text-amber-600 dark:text-amber-400 mt-1' },
  ].filter((note) => note.shown);
  const describedBy = [...notes.map((note) => `${id}-${note.suffix}`), ...(errorMessage ? [`${id}-error`] : [])].join(' ');

  const validate = (entered: ProviderSettingValue | undefined): string | true => {
    if (setting.type === 'bool') return true;
    const text = typeof entered === 'string' ? entered : '';
    if (text.trim() === '') {
      if (!needed || stored) return true;
      return t(setting.type === 'url' ? 'notificationProviders.urlRequired' : 'errors.required');
    }
    if (setting.type === 'url' && !isAddressWithScheme(text, setting.schemes)) {
      return setting.schemes
        ? t('notificationProviders.settingAddressSchemes', { value: setting.schemes.map((scheme) => `${scheme}://`).join(', ') })
        : t('notificationProviders.invalidUrl');
    }
    if (setting.type === 'number' && !isWholeNumber(text)) return t('notificationProviders.settingWholeNumber');
    return true;
  };

  const shared = {
    id,
    ...register(`settings.${setting.key}`, { validate }),
    'data-testid': id,
    disabled: removed,
    'aria-invalid': Boolean(errorMessage),
    'aria-describedby': describedBy || undefined,
  };

  const renderControl = () => {
    // Placeholders show an example, which would look like a value next to a saved one.
    const placeholder = stored ? undefined : setting.example || undefined;
    switch (setting.type) {
      case 'bool':
        return <input type="checkbox" {...shared} className={checkboxClassName} />;
      case 'select':
        return (
          <select {...shared} className={controlClassName}>
            {!setting.required && <option value="">{t('notificationProviders.pingletDefaultOption')}</option>}
            {setting.choices.map((choice) => (
              <option key={choice.value} value={choice.value}>{choice.label}</option>
            ))}
          </select>
        );
      case 'multiline':
      case 'list':
        return <textarea {...shared} rows={4} placeholder={placeholder} autoComplete="off" className={controlClassName} />;
      default: {
        const inputMode = setting.type === 'url' ? ('url' as const) : undefined;
        if (setting.secret) {
          return <Input {...shared} type="password" inputMode={inputMode} autoComplete="new-password" placeholder={placeholder} className={controlClassName} />;
        }
        return (
          <input
            {...shared}
            type={setting.type === 'number' ? 'number' : 'text'}
            step={setting.type === 'number' ? 1 : undefined}
            inputMode={inputMode}
            autoComplete="off"
            placeholder={placeholder}
            className={controlClassName}
          />
        );
      }
    }
  };

  const labelText = (
    <>
      {label}
      {needed && setting.type !== 'bool' && <> <span aria-hidden="true">*</span></>}
    </>
  );

  return (
    <div>
      {setting.type === 'bool' ? (
        <div className="flex items-center">
          {renderControl()}
          <label id={`${id}-label`} htmlFor={id} className="ml-2 block text-sm text-gray-700 dark:text-gray-300">{labelText}</label>
        </div>
      ) : (
        <>
          <label id={`${id}-label`} htmlFor={id} className={labelClassName}>{labelText}</label>
          <div className="mt-1">{renderControl()}</div>
        </>
      )}
      {notes.map((note) => (
        <p key={note.suffix} id={`${id}-${note.suffix}`} data-testid={`${id}-${note.suffix}`} className={note.className}>
          {note.text}
        </p>
      ))}
      {errorMessage && (
        <span id={`${id}-error`} data-testid={`${id}-error`} className={errorTextClassName}>{errorMessage}</span>
      )}
      {removable && (
        <div className="mt-2 flex items-center">
          <input
            id={`${id}-clear`}
            type="checkbox"
            {...register(`cleared_settings.${setting.key}`)}
            data-testid={`${id}-clear`}
            aria-describedby={`${id}-label`}
            className={checkboxClassName}
          />
          <label htmlFor={`${id}-clear`} className="ml-2 block text-sm text-gray-700 dark:text-gray-300">
            {t('notificationProviders.settingClear')}
          </label>
        </div>
      )}
    </div>
  );
};

interface GeneratedProviderFieldsProps {
  type: NotificationProviderType;
  register: UseFormRegister<ProviderFormValues>;
  control: Control<ProviderFormValues>;
  errors: FieldErrors<ProviderFormValues>;
  /** The provider being edited. Undefined when creating. */
  initialData?: Partial<NotificationProvider>;
}

/**
 * The settings of a provider type, drawn from the description the server returns. Render it with the type as its
 * React key, so no control is reused between types.
 */
export const GeneratedProviderFields: FC<GeneratedProviderFieldsProps> = ({ type, register, control, errors, initialData }) => {
  const { t } = useTranslation();
  const values = useWatch({ control, name: 'settings' });
  const choices = useWatch({ control, name: 'setting_groups' });
  const cleared = useWatch({ control, name: 'cleared_settings' });

  const storedSecrets = initialData?.stored_secrets ?? [];
  const hidden = unchosenKeys(type, choices);
  const moved = serverChanged(type, initialData, values);
  const groupIndexOf = (key: string) => type.exactly_one.findIndex((group) => group.includes(key));
  const settingByKey = (key: string) => type.settings.find((setting) => setting.key === key);

  const isRemoved = (key: string) => cleared?.[key] === true;
  const needsReentry = (key: string) => moved && storedSecrets.includes(key) && !isRemoved(key);
  // A group moves as one, so its radio buttons stay next to the setting they choose.
  const isAdvanced = (setting: ProviderSetting) => {
    const groupIndex = groupIndexOf(setting.key);
    return groupIndex < 0 ? setting.advanced : type.exactly_one[groupIndex].every((key) => settingByKey(key)?.advanced);
  };

  const advancedSettings = type.settings.filter(isAdvanced);
  const visibleAdvanced = advancedSettings.filter((setting) => !hidden.has(setting.key));

  // Advanced is closed by default. It opens when a field in it gets an error or must be entered again, and the
  // user can still close it afterwards.
  const openReason =
    visibleAdvanced.map((setting) => errors.settings?.[setting.key]).find(Boolean) ??
    visibleAdvanced.some((setting) => needsReentry(setting.key));
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [seenOpenReason, setSeenOpenReason] = useState<typeof openReason>(false);
  if (seenOpenReason !== openReason) {
    setSeenOpenReason(openReason);
    if (openReason) setAdvancedOpen(true);
  }

  const renderSetting = (setting: ProviderSetting) => {
    const { key } = setting;
    const inGroup = groupIndexOf(key) >= 0;
    const stored = storedSecrets.includes(key);
    return (
      <SettingField
        key={key}
        setting={setting}
        label={settingLabel(t, type.type, setting)}
        register={register}
        value={values?.[key]}
        errorMessage={errors.settings?.[key]?.message as string | undefined}
        stored={stored}
        needed={setting.required || inGroup}
        reenter={needsReentry(key)}
        // One setting of a group must stay, so it is replaced by choosing another one instead.
        removable={stored && !setting.required && !inGroup}
        removed={isRemoved(key)}
      />
    );
  };

  const renderGroup = (index: number) => {
    const group = type.exactly_one[index];
    const name = groupName(index);
    return (
      <fieldset key={name} className="space-y-2" data-testid={`provider-setting-${name}`}>
        <legend className={labelClassName}>{t('notificationProviders.settingChooseOne')}</legend>
        <div className="flex flex-wrap gap-4">
          {group.map((key) => {
            const setting = settingByKey(key);
            if (!setting) return null;
            const id = `provider-setting-${key}-choice`;
            return (
              <div key={key} className="flex items-center">
                <input
                  id={id}
                  type="radio"
                  value={key}
                  {...register(`setting_groups.${name}`)}
                  data-testid={id}
                  className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300"
                />
                <label htmlFor={id} className="ml-2 block text-sm text-gray-700 dark:text-gray-300">
                  {settingLabel(t, type.type, setting)}
                </label>
              </div>
            );
          })}
        </div>
        {type.settings.filter((setting) => group.includes(setting.key) && !hidden.has(setting.key)).map(renderSetting)}
      </fieldset>
    );
  };

  /** Draws settings in their described order. A group takes the place of its first setting. */
  const renderSettings = (settings: ProviderSetting[]) =>
    settings.map((setting) => {
      const groupIndex = groupIndexOf(setting.key);
      if (groupIndex < 0) return renderSetting(setting);
      const first = settings.find((candidate) => groupIndexOf(candidate.key) === groupIndex);
      return first === setting ? renderGroup(groupIndex) : null;
    });

  return (
    <div className="space-y-4" data-testid="provider-generated-fields">
      {renderSettings(type.settings.filter((setting) => !isAdvanced(setting)))}
      {advancedSettings.length > 0 && (
        <details
          className="rounded-md border border-gray-200 dark:border-gray-700 p-3"
          data-testid={`provider-${type.type}-advanced`}
          open={advancedOpen}
          onToggle={(event) => setAdvancedOpen(event.currentTarget.open)}
        >
          <summary className="cursor-pointer text-sm font-medium text-gray-700 dark:text-gray-300">
            {t('notificationProviders.pingletAdvanced')}
          </summary>
          <div className="mt-3 space-y-4">{renderSettings(advancedSettings)}</div>
        </details>
      )}
    </div>
  );
};
