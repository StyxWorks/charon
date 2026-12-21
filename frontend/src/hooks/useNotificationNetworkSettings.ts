import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import {
  getNotificationNetworkSettings,
  updateNotificationNetworkSettings,
  type NotificationNetworkSettings,
} from '../api/notifications';
import { toast } from '../utils/toast';

export const NOTIFICATION_NETWORK_SETTINGS_QUERY_KEY = ['notificationNetworkSettings'] as const;

/** Reads the private-network notification setting for every signed-in management user. */
export function useNotificationNetworkSettings() {
  return useQuery({
    queryKey: NOTIFICATION_NETWORK_SETTINGS_QUERY_KEY,
    queryFn: getNotificationNetworkSettings,
  });
}

/** Writes the private-network notification setting (admin only) and refreshes the cached value. */
export function useUpdateNotificationNetworkSettings() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: (settings: NotificationNetworkSettings) => updateNotificationNetworkSettings(settings),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: NOTIFICATION_NETWORK_SETTINGS_QUERY_KEY });
      toast.success(t('notificationProviders.privateNetwork.saved'));
    },
    onError: (err: Error) => {
      toast.error(err.message);
    },
  });
}
