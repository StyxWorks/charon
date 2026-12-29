import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import {
  getMatrixEncryption,
  resetMatrixEncryptionUser,
  setUpMatrixEncryption,
  type MatrixEncryptionSetupRequest,
  type MatrixEncryptionView,
} from '../api/matrixEncryption';

export const MATRIX_ENCRYPTION_QUERY_KEY = 'matrixEncryption';

/** Status, setup and "trust again" of one saved, encrypted Matrix provider. */
export function useMatrixEncryption(providerId: string) {
  const queryClient = useQueryClient();
  const queryKey = [MATRIX_ENCRYPTION_QUERY_KEY, providerId];

  // A save can change the status, so it is read again every time the panel opens.
  const view = useQuery({
    queryKey,
    queryFn: () => getMatrixEncryption(providerId),
    staleTime: 0,
  });

  const storeView = (data: MatrixEncryptionView) => queryClient.setQueryData(queryKey, data);
  const refresh = () => queryClient.invalidateQueries({ queryKey });

  const setUp = useMutation({
    mutationFn: (request: MatrixEncryptionSetupRequest) => setUpMatrixEncryption(providerId, request),
    // The request holds the recovery key, so a finished attempt is dropped from the cache at once.
    gcTime: 0,
    onSuccess: storeView,
    onError: refresh,
  });

  const resetUser = useMutation({
    mutationFn: (userId: string) => resetMatrixEncryptionUser(providerId, userId),
    onSuccess: storeView,
    onError: refresh,
  });

  return { view, setUp, resetUser };
}
