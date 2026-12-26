import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import {
  getProviderTypes,
  setProviderTypeEnabled,
  type NotificationProviderType,
  type ProviderTypeSwitch,
} from '../api/notificationProviderTypes';
import { toast } from '../utils/toast';

export const NOTIFICATION_PROVIDER_TYPES_QUERY_KEY = ['notificationProviderTypes'] as const;

/**
 * Reads the provider types Charon can offer. `data` stays undefined while they load or when loading failed, so a
 * caller can tell "not known yet" from "no such type".
 */
export function useNotificationProviderTypes() {
  return useQuery({
    queryKey: NOTIFICATION_PROVIDER_TYPES_QUERY_KEY,
    queryFn: getProviderTypes,
  });
}

/**
 * Switches a provider type on or off (admin only). The mutation stays pending until the types are read again, so a
 * switch never falls back to its old state in between.
 */
export function useSetProviderTypeEnabled() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ type, enabled }: ProviderTypeSwitch) => setProviderTypeEnabled(type, enabled),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: NOTIFICATION_PROVIDER_TYPES_QUERY_KEY }),
        queryClient.invalidateQueries({ queryKey: ['notificationProviders'] }),
      ]),
    onError: (err: Error) => toast.error(err.message),
  });
}

/** Finds a provider type by name, ignoring case. */
export const findProviderType = (
  types: readonly NotificationProviderType[] | undefined,
  type: string | undefined,
): NotificationProviderType | undefined => {
  const normalized = type?.toLowerCase();
  return types?.find((candidate) => candidate.type === normalized);
};
