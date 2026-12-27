import { Bell } from 'lucide-react';
import { Fragment, useId, useRef, useState, type FC } from 'react';
import { useTranslation } from 'react-i18next';

import { Button } from '../components/ui/Button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../components/ui/Dialog';
import { EmptyState } from '../components/ui/EmptyState';
import { Input } from '../components/ui/Input';
import { Switch } from '../components/ui/Switch';
import { useNotificationProviderTypes, useSetProviderTypeEnabled } from '../hooks/useNotificationProviderTypes';

import type { NotificationProviderType } from '../api/notificationProviderTypes';

const FALLBACK_CATEGORY = 'other';

interface CategoryGroup {
  category: string;
  label: string;
  types: NotificationProviderType[];
}

const categoriesOf = (type: NotificationProviderType): string[] =>
  type.categories.length > 0 ? type.categories : [FALLBACK_CATEGORY];

/** Groups types by their first category: groups by label with "other" last, types in the order of the server. */
const groupByCategory = (
  types: NotificationProviderType[],
  labelOf: (category: string) => string,
): CategoryGroup[] => {
  const groups = new Map<string, CategoryGroup>();
  for (const type of types) {
    const [category] = categoriesOf(type);
    const group = groups.get(category) ?? { category, label: labelOf(category), types: [] };
    group.types.push(type);
    groups.set(category, group);
  }
  return [...groups.values()].sort((a, b) =>
    Number(a.category === FALLBACK_CATEGORY) - Number(b.category === FALLBACK_CATEGORY) || a.label.localeCompare(b.label));
};

const ProviderTypeRow: FC<{ type: NotificationProviderType }> = ({ type }) => {
  const { t } = useTranslation();
  const { mutate, isPending, variables } = useSetProviderTypeEnabled();
  const [isConfirming, setIsConfirming] = useState(false);
  const switchRef = useRef<HTMLInputElement>(null);
  const id = useId();
  const nameId = `${id}-name`;
  const savedId = `${id}-saved`;

  const setEnabled = (enabled: boolean) => mutate({ type: type.type, enabled });

  const handleChange = (enabled: boolean) => {
    // Ignored rather than disabled while saving: disabling the switch would drop keyboard focus.
    if (isPending) return;
    if (!enabled && type.saved_count > 0) {
      setIsConfirming(true);
    } else {
      setEnabled(enabled);
    }
  };

  return (
    <div className="flex items-center justify-between gap-4 py-3" data-testid={`provider-type-row-${type.type}`}>
      <div>
        <span id={nameId} className="block text-sm font-medium text-content-primary">{type.display_name}</span>
        <span id={savedId} className="block text-xs text-content-secondary">
          {t('notificationProviders.providerTypes.savedCount', { count: type.saved_count })}
        </span>
      </div>
      <Switch
        ref={switchRef}
        id={`${id}-switch`}
        role="switch"
        aria-labelledby={nameId}
        aria-describedby={savedId}
        aria-busy={isPending}
        checked={isPending ? variables.enabled : type.enabled}
        onCheckedChange={handleChange}
      />

      <Dialog open={isConfirming} onOpenChange={setIsConfirming}>
        <DialogContent
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            switchRef.current?.focus();
          }}
        >
          <DialogHeader>
            <DialogTitle>{t('notificationProviders.providerTypes.switchOffTitle', { name: type.display_name })}</DialogTitle>
            <DialogDescription>
              {t('notificationProviders.providerTypes.switchOffMessage', { count: type.saved_count })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="secondary" onClick={() => setIsConfirming(false)}>{t('common.cancel')}</Button>
            <Button
              variant="danger"
              onClick={() => {
                setIsConfirming(false);
                setEnabled(false);
              }}
            >
              {t('notificationProviders.providerTypes.switchOffConfirm')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
};

const ProviderTypeList: FC<{ types: NotificationProviderType[] }> = ({ types }) => {
  const { t } = useTranslation();
  const [query, setQuery] = useState('');

  // A category this version has no text for shows under the name the server gave it.
  const labelOf = (category: string) =>
    t(`notificationProviders.providerTypes.categories.${category}`, { defaultValue: category });

  const needle = query.trim().toLowerCase();
  const matches = types.filter((type) =>
    [type.display_name, type.type, ...categoriesOf(type).flatMap((category) => [category, labelOf(category)])]
      .some((text) => text.toLowerCase().includes(needle)));

  return (
    <div className="space-y-4">
      <Input
        type="search"
        label={t('notificationProviders.providerTypes.search')}
        value={query}
        onChange={(event) => setQuery(event.target.value)}
      />
      <p role="status" aria-live="polite" className="text-sm text-content-secondary">
        {t('notificationProviders.providerTypes.resultCount', { count: matches.length })}
      </p>

      {matches.length === 0 ? (
        <EmptyState
          title={t('notificationProviders.providerTypes.noMatchesTitle')}
          description={t('notificationProviders.providerTypes.noMatchesDescription')}
        />
      ) : (
        // One list, so its length is announced once. Each category heading sits in the first item of its group.
        <ul aria-label={t('notificationProviders.providerTypes.listLabel')}>
          {groupByCategory(matches, labelOf).map((group) => (
            <Fragment key={group.category}>
              {group.types.map((type, index) => (
                <li key={type.type} className="border-b border-border">
                  {index === 0 && (
                    <h2 className="pt-6 pb-2 text-lg font-semibold text-content-primary">{group.label}</h2>
                  )}
                  <ProviderTypeRow type={type} />
                </li>
              ))}
            </Fragment>
          ))}
        </ul>
      )}
    </div>
  );
};

/** Lets an admin choose which notification provider types can be added and can send. */
const NotificationProviderTypes: FC = () => {
  const { t } = useTranslation();
  const { data: types, isError } = useNotificationProviderTypes();

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold text-content-primary flex items-center gap-2">
          <Bell className="w-6 h-6" aria-hidden="true" />
          {t('notificationProviders.providerTypes.title')}
        </h1>
        <p className="mt-1 text-sm text-content-secondary">{t('notificationProviders.providerTypes.description')}</p>
      </div>

      {types && <ProviderTypeList types={types} />}
      {!types && isError && (
        <p role="alert" className="text-sm text-content-secondary">{t('notificationProviders.typesLoadFailed')}</p>
      )}
      {!types && !isError && <p className="text-sm text-content-secondary">{t('common.loading')}</p>}
    </div>
  );
};

export default NotificationProviderTypes;
