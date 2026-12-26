import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi, beforeEach } from 'vitest'

import * as securityApi from '../../api/security'
import { useAuth } from '../../hooks/useAuth'
import {
  appendTrustedProxyLine,
  hasTrustedProxyLine,
  hostRange,
  parseTrustedProxyLines,
} from '../../utils/trustedProxyLines'
import { TrustedProxiesCard } from '../TrustedProxiesCard'

vi.mock('../../api/security')
vi.mock('../../hooks/useAuth', () => ({ useAuth: vi.fn() }))

type Response = securityApi.TrustedProxiesResponse

const adminResponse = (overrides: Partial<Response> = {}): Response => ({
  proxies: ['172.18.0.5/32'],
  source: 'setting',
  dropped_entries: [],
  always_trusted: ['127.0.0.1/32', '::1/128'],
  api_layer: [],
  warnings: [],
  detected_proxies: [],
  trusted_gateways: [],
  ...overrides,
})

const detected = (overrides: Partial<securityApi.DetectedProxy> = {}): securityApi.DetectedProxy => ({
  address: '172.18.0.9',
  kind: 'proxy',
  attached: true,
  requests: 415,
  forwarded_requests: 412,
  last_seen: '2026-12-26T10:00:00Z',
  ...overrides,
})

const standardResponse = (): Response => ({
  source: 'environment',
  always_trusted: ['127.0.0.1/32', '::1/128'],
  has_proxies: true,
})

/** An HTTP refusal the way the shared client surfaces it: an AxiosError-shaped error with a response. */
const refusal = (status: number, data: Record<string, unknown>) =>
  Object.assign(new Error(`Request failed with status code ${status}`), {
    isAxiosError: true,
    response: { status, data },
  })

const renderCard = () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={queryClient}>
      <TrustedProxiesCard />
    </QueryClientProvider>,
  )
}

const asAdmin = () => vi.mocked(useAuth).mockReturnValue({ user: { role: 'admin' } } as unknown as ReturnType<typeof useAuth>)
const asStandardUser = () =>
  vi.mocked(useAuth).mockReturnValue({ user: { role: 'user' } } as unknown as ReturnType<typeof useAuth>)

/** The card region once the list has loaded (the region exists while the skeleton shows). */
const findCard = async () => {
  const card = await screen.findByRole('region', { name: 'Trusted proxies' })
  await waitFor(() => expect(within(card).queryByTestId('trusted-proxies-skeleton')).not.toBeInTheDocument())
  return card
}

describe('parseTrustedProxyLines (shared with the card)', () => {
  it('splits on line breaks, trims, and drops blank lines', () => {
    expect(parseTrustedProxyLines(' 10.0.0.1 \r\n\n  fd00::5/128\n')).toEqual(['10.0.0.1', 'fd00::5/128'])
  })

  it('returns no entries for an empty field', () => {
    expect(parseTrustedProxyLines('   \n')).toEqual([])
  })
})

describe('host range helpers', () => {
  it('writes a single address as its host range', () => {
    expect(hostRange('10.0.0.1')).toBe('10.0.0.1/32')
    expect(hostRange('fd00::5')).toBe('fd00::5/128')
  })

  it.each([
    ['10.0.0.1', '10.0.0.1', true],
    [' 10.0.0.1/32 ', '10.0.0.1', true],
    ['10.9.9.9\nFD00::5/128', 'fd00::5', true],
    ['10.0.0.0/24', '10.0.0.1', false],
    ['10.0.0.11', '10.0.0.1', false],
    ['', '10.0.0.1', false],
  ])('finds in %j the address %s: %s', (text, address, expected) => {
    expect(hasTrustedProxyLine(text, address)).toBe(expected)
  })

  it.each([
    ['', '10.0.0.1'],
    ['a\n', 'a\n10.0.0.1'],
    ['a', 'a\n10.0.0.1'],
  ])('appends to %j without a blank line', (text, expected) => {
    expect(appendTrustedProxyLine(text, '10.0.0.1')).toBe(expected)
  })
})

describe('<TrustedProxiesCard />', () => {
  beforeEach(() => {
    vi.mocked(securityApi.getTrustedProxies).mockReset()
    vi.mocked(securityApi.saveTrustedProxies).mockReset()
    vi.mocked(securityApi.resetTrustedProxies).mockReset()
    asAdmin()
  })

  it('shows a skeleton while loading', () => {
    vi.mocked(securityApi.getTrustedProxies).mockReturnValue(new Promise(() => {}))
    renderCard()

    expect(screen.getByTestId('trusted-proxies-skeleton')).toBeInTheDocument()
  })

  it('shows a load error when the list cannot be read', async () => {
    vi.mocked(securityApi.getTrustedProxies).mockRejectedValue(new Error('down'))
    renderCard()

    expect(await screen.findByText('The trusted proxy list could not be loaded.')).toBeInTheDocument()
  })

  it('shows the saved list, the loopback entries and the API-layer note to an administrator', async () => {
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse({ api_layer: ['10.9.0.0/16'] }))
    renderCard()

    const card = await findCard()
    expect(within(card).getByRole('textbox', { name: 'Trusted proxies' })).toHaveValue('172.18.0.5/32')
    expect(card).toHaveTextContent('Always trusted: 127.0.0.1/32, ::1/128')
    expect(card).toHaveTextContent('CHARON_TRUSTED_PROXIES')
    expect(card).toHaveTextContent('10.9.0.0/16')
    expect(within(card).getByRole('button', { name: 'Save' })).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Reset to default' })).toBeInTheDocument()
  })

  it('names the environment as the source, lists dropped entries, and offers no reset', async () => {
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(
      adminResponse({ proxies: [], source: 'environment', dropped_entries: ['8.0.0.0/4'] }),
    )
    renderCard()

    const card = await findCard()
    expect(card).toHaveTextContent('Using CHARON_TRUSTED_PROXIES from the environment')
    expect(card).toHaveTextContent('8.0.0.0/4')
    expect(within(card).queryByRole('button', { name: 'Reset to default' })).not.toBeInTheDocument()
  })

  it('names the default when nothing is set anywhere', async () => {
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse({ proxies: [], source: 'default' }))
    renderCard()

    expect(await findCard()).toHaveTextContent('Using the default, loopback only')
  })

  it('saves each non-blank line as one entry and reports the saved list', async () => {
    const user = userEvent.setup()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse())
    vi.mocked(securityApi.saveTrustedProxies).mockResolvedValue(
      adminResponse({ proxies: ['10.0.0.0/8', '172.18.0.5/32'], warnings: ['10.0.0.0/8 is a wide range; every address in it is trusted as a proxy'] }),
    )
    renderCard()

    const card = await findCard()
    const field = within(card).getByRole('textbox', { name: 'Trusted proxies' })
    await user.clear(field)
    await user.type(field, '10.0.0.1{enter}  172.18.0.5 {enter}{enter}')
    await user.click(within(card).getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(securityApi.saveTrustedProxies).toHaveBeenCalledWith(['10.0.0.1', '172.18.0.5']),
    )
    expect(await within(card).findByRole('status')).toHaveTextContent('Trusted proxies saved.')
    expect(card).toHaveTextContent('10.0.0.0/8 is a wide range')
  })

  it('names the refused entry under the field and keeps the typed text', async () => {
    const user = userEvent.setup()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse())
    vi.mocked(securityApi.saveTrustedProxies).mockRejectedValue(
      refusal(400, { error_code: 'trusted_proxy_invalid', entry: 'not-an-address' }),
    )
    renderCard()

    const card = await findCard()
    const field = within(card).getByRole('textbox', { name: 'Trusted proxies' })
    await user.clear(field)
    await user.type(field, 'not-an-address')
    await user.click(within(card).getByRole('button', { name: 'Save' }))

    expect(await within(card).findByRole('alert')).toHaveTextContent('"not-an-address" is not an IP address or CIDR range.')
    expect(field).toHaveValue('not-an-address')
    expect(within(card).queryByRole('status')).not.toBeInTheDocument()
  })

  it('explains a too-broad entry', async () => {
    const user = userEvent.setup()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse())
    vi.mocked(securityApi.saveTrustedProxies).mockRejectedValue(
      refusal(400, { error_code: 'trusted_proxy_too_broad', entry: '0.0.0.0/0' }),
    )
    renderCard()

    const card = await findCard()
    await user.click(within(card).getByRole('button', { name: 'Save' }))

    expect(await within(card).findByRole('alert')).toHaveTextContent('"0.0.0.0/0" covers too wide a range')
  })

  it('explains a list over the entry limit', async () => {
    const user = userEvent.setup()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse())
    vi.mocked(securityApi.saveTrustedProxies).mockRejectedValue(refusal(400, { error_code: 'trusted_proxies_too_many' }))
    renderCard()

    const card = await findCard()
    await user.click(within(card).getByRole('button', { name: 'Save' }))

    expect(await within(card).findByRole('alert')).toHaveTextContent('at most 64 entries')
  })

  it('shows the generic failure text for an unexpected refusal', async () => {
    const user = userEvent.setup()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse())
    vi.mocked(securityApi.saveTrustedProxies).mockRejectedValue(
      refusal(500, { error: 'Failed to reload configuration' }),
    )
    renderCard()

    const card = await findCard()
    await user.click(within(card).getByRole('button', { name: 'Save' }))

    expect(await within(card).findByRole('alert')).toHaveTextContent('The trusted proxy list could not be saved.')
  })

  it('clears the saved list on reset and reports it', async () => {
    const user = userEvent.setup()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse())
    vi.mocked(securityApi.resetTrustedProxies).mockResolvedValue(
      adminResponse({ proxies: [], source: 'default' }),
    )
    renderCard()

    const card = await findCard()
    await user.click(within(card).getByRole('button', { name: 'Reset to default' }))

    expect(securityApi.resetTrustedProxies).toHaveBeenCalledTimes(1)
    expect(await within(card).findByRole('status')).toHaveTextContent('Saved list cleared.')
  })

  it('shows the reset failure through the generic text', async () => {
    const user = userEvent.setup()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse())
    vi.mocked(securityApi.resetTrustedProxies).mockRejectedValue(refusal(500, { error: 'Failed to reload configuration' }))
    renderCard()

    const card = await findCard()
    await user.click(within(card).getByRole('button', { name: 'Reset to default' }))

    expect(await within(card).findByRole('alert')).toHaveTextContent('The trusted proxy list could not be saved.')
  })

  describe('untrusted proxy notice', () => {
    const NOTICE =
      "Requests arrive through 172.18.0.9, which is not trusted, so Charon shows its address instead of your visitors'."
    const CONSEQUENCE =
      'Charon will then believe every visitor address that 172.18.0.9 sends. Add it only if it is your proxy.'
    const NOT_ATTACHED = 'Do not add it if it is a router or another device that only passes visitors on.'
    const addButton = (card: HTMLElement) => within(card).getByRole('button', { name: 'Add to list' })

    const showDetected = async (...proxies: securityApi.DetectedProxy[]) => {
      vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(adminResponse({ detected_proxies: proxies }))
      renderCard()
      return findCard()
    }

    it('names an attached proxy with the consequence tied to the button', async () => {
      const card = await showDetected(detected())

      expect(card).toHaveTextContent(NOTICE)
      expect(card).not.toHaveTextContent(NOT_ATTACHED)
      expect(addButton(card)).toHaveAccessibleDescription(`${NOTICE} ${CONSEQUENCE}`)
      expect(within(card).queryByRole('alert')).not.toBeInTheDocument()
    })

    it('adds a warning for a proxy that is not attached', async () => {
      const card = await showDetected(detected({ attached: false }))

      expect(card).toHaveTextContent(NOTICE)
      expect(card).toHaveTextContent(CONSEQUENCE)
      expect(card).toHaveTextContent(NOT_ATTACHED)
      expect(addButton(card)).toBeEnabled()
    })

    it.each([
      [
        'gateway',
        'Requests with a forwarded address arrive through 172.18.0.9, a network gateway. Trust it only if your proxy runs on the server itself and visitors cannot reach Charon another way.',
      ],
      [
        'unknown',
        'Requests with a forwarded address arrive through 172.18.0.9. Charon could not tell whether it is a proxy.',
      ],
    ] as const)('reports a %s address without a button, even when it is attached', async (kind, text) => {
      const card = await showDetected(detected({ kind, attached: true }))

      expect(card).toHaveTextContent(text)
      expect(within(card).queryByRole('button', { name: 'Add to list' })).not.toBeInTheDocument()
    })

    it('cautions about trusted network gateways', async () => {
      vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(
        adminResponse({ trusted_gateways: ['172.18.0.1', '172.19.0.1'] }),
      )
      renderCard()

      expect(await findCard()).toHaveTextContent(
        'Your list includes a network gateway (172.18.0.1, 172.19.0.1). Visitors who arrive through it can choose the address Charon records. Keep it only if your proxy runs on the server itself and visitors cannot reach Charon another way.',
      )
    })

    it('appends the address to unsaved text, moves focus to the box and saves nothing', async () => {
      const user = userEvent.setup()
      const card = await showDetected(detected())
      const field = within(card).getByRole('textbox', { name: 'Trusted proxies' })
      await user.type(field, '{enter}10.0.0.7')

      await user.click(addButton(card))

      expect(field).toHaveValue('172.18.0.5/32\n10.0.0.7\n172.18.0.9')
      expect(field).toHaveFocus()
      expect(addButton(card)).toBeDisabled()
      expect(securityApi.saveTrustedProxies).not.toHaveBeenCalled()
    })

    it('disables the button while the box has the address as a host range', async () => {
      const user = userEvent.setup()
      const card = await showDetected(detected())
      const field = within(card).getByRole('textbox', { name: 'Trusted proxies' })

      await user.type(field, '{enter}172.18.0.9/32')
      expect(addButton(card)).toBeDisabled()
      await user.clear(field)
      expect(addButton(card)).toBeEnabled()
    })

    it('disables the button while a save runs', async () => {
      const user = userEvent.setup()
      vi.mocked(securityApi.saveTrustedProxies).mockReturnValue(new Promise(() => {}))
      const card = await showDetected(detected())

      await user.click(within(card).getByRole('button', { name: 'Save' }))

      await waitFor(() => expect(addButton(card)).toBeDisabled())
    })

    it('drops the saved message once an address is added, because the box is unsaved again', async () => {
      const user = userEvent.setup()
      vi.mocked(securityApi.saveTrustedProxies).mockResolvedValue(adminResponse({ detected_proxies: [detected()] }))
      const card = await showDetected(detected())
      await user.click(within(card).getByRole('button', { name: 'Save' }))
      expect(await within(card).findByRole('status')).toHaveTextContent('Trusted proxies saved.')

      await user.click(addButton(card))

      await waitFor(() => expect(within(card).queryByRole('status')).not.toBeInTheDocument())
    })
  })

  it('hides the editable list and shows the administrators-only note to a standard user', async () => {
    asStandardUser()
    vi.mocked(securityApi.getTrustedProxies).mockResolvedValue(standardResponse())
    renderCard()

    const card = await findCard()
    expect(within(card).queryByRole('textbox')).not.toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
    expect(card).toHaveTextContent('Only administrators can change this setting.')
    expect(card).toHaveTextContent('Using CHARON_TRUSTED_PROXIES from the environment')
    expect(card).not.toHaveTextContent('CHARON_TRUSTED_PROXIES on the server')
  })
})
