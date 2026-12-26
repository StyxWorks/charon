import { useQuery } from '@tanstack/react-query';

import { getProviderTypes, type NotificationProviderType } from '../api/notificationProviderTypes';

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

/** Finds a provider type by name, ignoring case. */
export const findProviderType = (
  types: readonly NotificationProviderType[] | undefined,
  type: string | undefined,
): NotificationProviderType | undefined => {
  const normalized = type?.toLowerCase();
  return types?.find((candidate) => candidate.type === normalized);
};
