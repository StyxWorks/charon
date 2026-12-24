import { Server } from 'lucide-react';
import { useTranslation } from 'react-i18next';

import { useNotificationNetworkSettings, useUpdateNotificationNetworkSettings } from '../../hooks/useNotificationNetworkSettings';
import { Card } from '../ui/Card';
import { Skeleton } from '../ui/Skeleton';
import { Switch } from '../ui/Switch';

const SWITCH_ID = 'allow-private-destinations';

interface PrivateNetworkCardProps {
  isAdmin: boolean;
}

/**
 * Notifications page card for the private-network setting. Admins can change the switch; standard users
 * see the current value read-only. Nothing here prompts anyone to act (Passive UI, No Nudges).
 */
export const PrivateNetworkCard = ({ isAdmin }: PrivateNetworkCardProps) => {
  const { t } = useTranslation();
  const settingsQuery = useNotificationNetworkSettings();
  const updateMutation = useUpdateNotificationNetworkSettings();

  const switchLabel = t('notificationProviders.privateNetwork.switchLabel');
  const allowPrivate = settingsQuery.data?.allow_private_destinations ?? false;

  return (
    <Card className="p-6" data-testid="private-network-card">
      <h3 className="text-xl font-semibold text-gray-900 dark:text-white flex items-center gap-2 mb-2">
        <Server className="w-5 h-5" aria-hidden="true" />
        {t('notificationProviders.privateNetwork.title')}
      </h3>
      <p className="text-sm text-gray-500 dark:text-gray-400 mb-4">
        {t('notificationProviders.privateNetwork.description')}
      </p>

      {settingsQuery.isLoading && <Skeleton variant="circular" className="h-6 w-11" data-testid="private-network-loading" />}

      {settingsQuery.isError && (
        <p className="text-sm text-gray-500 dark:text-gray-400" data-testid="private-network-error">
          {t('notificationProviders.privateNetwork.loadFailed')}
        </p>
      )}

      {settingsQuery.isSuccess && (
        <div className="flex items-center justify-between gap-4">
          <Switch
            id={SWITCH_ID}
            role="switch"
            aria-label={switchLabel}
            data-testid="allow-private-destinations-switch"
            checked={allowPrivate}
            disabled={!isAdmin || updateMutation.isPending}
            onCheckedChange={(checked) => updateMutation.mutate({ allow_private_destinations: checked })}
          />
          <span className="text-sm font-medium text-gray-700 dark:text-gray-300">{switchLabel}</span>
        </div>
      )}

      {!isAdmin && (
        <p className="text-xs text-gray-500 dark:text-gray-400 mt-3" data-testid="private-network-admin-only">
          {t('notificationProviders.privateNetwork.adminOnly')}
        </p>
      )}
    </Card>
  );
};
