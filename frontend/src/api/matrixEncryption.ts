import { isAxiosError } from 'axios';

import client from './client';

/** What happens to an alert that cannot be encrypted. */
export type EncryptionFailureMode = 'skip' | 'notice' | 'plain';

/** The `encryption` object of a Matrix provider, as returned by the server and as sent on save. */
export interface ProviderEncryption {
  enabled: boolean;
  allowed_users?: string[];
  on_failure?: EncryptionFailureMode;
  /** Request-only: required when a save newly leaves the provider sending unencrypted on failure. */
  acknowledge_plaintext?: boolean;
}

export type EncryptionStatus = 'off' | 'not_set_up' | 'ready' | 'needs_attention';

export interface SkippedRecipient {
  user_id: string;
  device_id: string;
  reason: string;
  /** Whether the admin may trust this person again. */
  can_reset: boolean;
}

export interface MatrixEncryptionView {
  enabled: boolean;
  status: EncryptionStatus;
  setup_at: string | null;
  last_error: { code: string; message: string; at: string } | null;
  skipped: SkippedRecipient[] | null;
  skipped_total: number;
}

export interface MatrixEncryptionSetupRequest {
  recovery_key?: string;
  start_over: boolean;
}

/** Setup, reset-user and test talk to the homeserver several times, so they outlast the default timeout. */
export const ENCRYPTION_REQUEST_TIMEOUT_MS = 75_000;

const encryptionPath = (id: string) => `/notifications/providers/${encodeURIComponent(id)}/encryption`;

export const getMatrixEncryption = async (id: string) => {
  const response = await client.get<MatrixEncryptionView>(encryptionPath(id));
  return response.data;
};

export const setUpMatrixEncryption = async (id: string, request: MatrixEncryptionSetupRequest) => {
  const response = await client.post<MatrixEncryptionView>(`${encryptionPath(id)}/setup`, request, {
    timeout: ENCRYPTION_REQUEST_TIMEOUT_MS,
  });
  return response.data;
};

export const resetMatrixEncryptionUser = async (id: string, userId: string) => {
  const response = await client.post<MatrixEncryptionView>(
    `${encryptionPath(id)}/reset-user`,
    { user_id: userId },
    { timeout: ENCRYPTION_REQUEST_TIMEOUT_MS },
  );
  return response.data;
};

/** The `code` of a refused encryption request, if the server sent one. */
export const encryptionErrorCode = (error: unknown): string | undefined =>
  isAxiosError<{ code?: string }>(error) ? error.response?.data?.code : undefined;
