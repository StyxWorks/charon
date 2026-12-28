/**
 * Splits the trusted-proxy field into one entry per non-blank line. The server validates and canonicalises the entries.
 * @param text - The raw field value
 * @returns The trimmed, non-empty lines
 */
export function parseTrustedProxyLines(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line !== '')
}

/**
 * Writes a single address as the range that covers only that address.
 * @param address - An IPv4 or IPv6 address
 * @returns The address with `/32` (IPv4) or `/128` (IPv6)
 */
export function hostRange(address: string): string {
  return `${address}${address.includes(':') ? '/128' : '/32'}`
}

/**
 * Whether the trusted-proxy field already lists an address, on its own or as a host range.
 * @param text - The raw field value
 * @param address - The address to look for
 */
export function hasTrustedProxyLine(text: string, address: string): boolean {
  const wanted = [address, hostRange(address)].map((entry) => entry.toLowerCase())
  return parseTrustedProxyLines(text).some((line) => wanted.includes(line.toLowerCase()))
}

/**
 * Adds an address as a new last line and keeps everything already in the field.
 * @param text - The raw field value
 * @param address - The address to add
 */
export function appendTrustedProxyLine(text: string, address: string): string {
  const separator = text === '' || text.endsWith('\n') ? '' : '\n'
  return `${text}${separator}${address}`
}
