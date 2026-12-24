import type { AppriseProviderFormValues } from './AppriseProviderFields';
import type { FC } from 'react';
import type { UseFormRegister } from 'react-hook-form';


interface ClearSavedTokenCheckboxProps {
  /** DOM id, also used as the label target. */
  id: string;
  testId: string;
  label: string;
  register: UseFormRegister<AppriseProviderFormValues>;
}

/**
 * Asks the server to remove a stored credential. It writes the shared top-level `clear_token` field,
 * which the form reads to disable the token input and to drop the token from the request.
 */
export const ClearSavedTokenCheckbox: FC<ClearSavedTokenCheckboxProps> = ({ id, testId, label, register }) => (
  <div className="flex items-center">
    <input
      id={id}
      type="checkbox"
      {...register('clear_token')}
      data-testid={testId}
      className="h-4 w-4 text-blue-600 focus:ring-blue-500 border-gray-300 rounded"
    />
    <label htmlFor={id} className="ml-2 block text-sm text-gray-700 dark:text-gray-300">
      {label}
    </label>
  </div>
);
