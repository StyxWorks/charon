/**
 * The credential values to send. A field that was typed in and cleared again counts as not filled in: the server would
 * otherwise replace the saved credentials with blank ones.
 */
export function filledCredentials(values: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(values).filter(([, value]) => value !== ''))
}
