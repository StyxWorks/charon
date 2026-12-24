import { test, expect } from './fixtures/test';
import { waitForAPIHealth } from './utils/api-helpers';
import { waitForLoadingComplete } from './utils/wait-helpers';

// The Uptime list page reads the batch summary (useUptimeSummary -> GET /uptime/monitors/summary?beats=30),
// not GET /uptime/monitors. The glob must match the query string, so it ends in `*`.
const UPTIME_SUMMARY_API = '**/api/v1/uptime/monitors/summary*';
const UPTIME_MONITOR_HISTORY_API = '**/api/v1/uptime/monitors/*/history*';

const MOCK_AGENT_UUID = 'aaaabbbb-cccc-dddd-eeee-ffffffffffff';
const MOCK_TAILSCALE_IP = '100.99.23.57';

const MOCK_ORTHRUS_MONITOR_BASE = {
  id: 'monitor-orthrus-1',
  name: 'Remote Server (Orthrus)',
  type: 'orthrus',
  url: MOCK_AGENT_UUID,
  enabled: true,
  interval: 60,
  latency: 1,
  max_retries: 3,
  last_check: '2025-01-01T00:01:00Z',
  upstream_host: MOCK_TAILSCALE_IP,
};

const MOCK_TCP_MONITOR_SAME_IP = {
  id: 'monitor-tcp-1',
  name: 'Dockhand Service',
  type: 'tcp',
  url: `${MOCK_TAILSCALE_IP}:3001`,
  enabled: true,
  interval: 60,
  latency: 5,
  max_retries: 3,
  last_check: '2025-01-01T00:01:00Z',
  upstream_host: MOCK_TAILSCALE_IP,
};

interface MockMonitor {
  id: string;
  name: string;
  type: string;
  url: string;
  enabled: boolean;
  status: string;
  interval: number;
  latency: number;
  max_retries: number;
  last_check: string;
  proxy_host_id?: number;
  remote_server_id?: number;
}

interface MockHeartbeat {
  id: number;
  monitor_id: string;
  status: string;
  latency: number;
  message: string;
  created_at: string;
}

function makeHeartbeat(monitorId: string, status: 'up' | 'down', message: string): MockHeartbeat {
  return {
    id: 1,
    monitor_id: monitorId,
    status,
    latency: 1,
    message,
    created_at: '2025-01-01T00:01:00Z',
  };
}

// Builds one row of GET /uptime/monitors/summary (MonitorSummary in the frontend API client).
// The card derives its status from the last entry of recent_beats, so the heartbeats are embedded here.
function toSummaryRow(monitor: MockMonitor, history: MockHeartbeat[]) {
  return {
    id: monitor.id,
    name: monitor.name,
    type: monitor.type,
    url: monitor.url,
    enabled: monitor.enabled,
    status: monitor.status,
    latency: monitor.latency,
    last_check: monitor.last_check,
    interval: monitor.interval,
    max_retries: monitor.max_retries,
    proxy_host_id: monitor.proxy_host_id ?? null,
    remote_server_id: monitor.remote_server_id ?? null,
    uptime_24h: null,
    recent_beats: history.map(({ status, latency, created_at }) => ({ status, latency, created_at })),
    icon: null,
  };
}

async function setupUptimePage(
  page: import('@playwright/test').Page,
  monitors: MockMonitor[],
  historyByMonitorId: Record<string, MockHeartbeat[]> = {},
) {
  await page.route(UPTIME_MONITOR_HISTORY_API, async (route) => {
    const url = route.request().url();
    const match = url.match(/\/uptime\/monitors\/([^/]+)\/history/);
    const monitorId = match?.[1] ?? '';
    const history = historyByMonitorId[monitorId] ?? [];
    await route.fulfill({ json: history });
  });

  await page.route(UPTIME_SUMMARY_API, async (route) => {
    if (route.request().method() === 'GET') {
      const rows = monitors.map((monitor) => toSummaryRow(monitor, historyByMonitorId[monitor.id] ?? []));
      await route.fulfill({ json: rows });
    } else {
      await route.continue();
    }
  });

  await page.goto('/uptime');
  await waitForLoadingComplete(page);
}

test.describe('Uptime monitoring — Orthrus monitor type', () => {
  test.beforeEach(async ({ request }) => {
    await waitForAPIHealth(request);
  });

  test('Uptime dashboard — Orthrus monitor shows "up" badge when API reports connected', async ({ page }) => {
    const monitor = { ...MOCK_ORTHRUS_MONITOR_BASE, status: 'up' };
    const heartbeat = makeHeartbeat(monitor.id, 'up', 'Orthrus session active');

    await setupUptimePage(page, [monitor], { [monitor.id]: [heartbeat] });

    await test.step('verify UP status badge is displayed for orthrus monitor', async () => {
      const statusBadge = page.getByTestId('status-badge');
      await expect(statusBadge).toBeVisible({ timeout: 8000 });
      await expect(statusBadge).toHaveAttribute('data-status', 'up');
      await expect(statusBadge).toHaveAttribute('aria-label', 'UP');
    });

    await test.step('verify monitor card shows ORTHRUS type badge', async () => {
      const monitorCard = page.getByTestId('monitor-card');
      await expect(monitorCard).toBeVisible();
      await expect(monitorCard).toContainText('ORTHRUS');
    });
  });

  test('Uptime dashboard — Orthrus monitor shows "down" badge when API reports disconnected', async ({ page }) => {
    const monitor = { ...MOCK_ORTHRUS_MONITOR_BASE, status: 'down' };
    const heartbeat = makeHeartbeat(monitor.id, 'down', 'Orthrus agent not connected');

    await setupUptimePage(page, [monitor], { [monitor.id]: [heartbeat] });

    await test.step('verify DOWN status badge is displayed for disconnected orthrus monitor', async () => {
      const statusBadge = page.getByTestId('status-badge');
      await expect(statusBadge).toBeVisible({ timeout: 8000 });
      await expect(statusBadge).toHaveAttribute('data-status', 'down');
      await expect(statusBadge).toHaveAttribute('aria-label', 'DOWN');
    });
  });

  test('Uptime monitor target column — type "orthrus" does not show a raw IP:port', async ({ page }) => {
    const monitor = { ...MOCK_ORTHRUS_MONITOR_BASE, status: 'up' };
    const heartbeat = makeHeartbeat(monitor.id, 'up', 'Orthrus session active');

    await setupUptimePage(page, [monitor], { [monitor.id]: [heartbeat] });

    await test.step('verify monitor URL is agent UUID, not a raw IP:port address', async () => {
      const monitorCard = page.getByTestId('monitor-card');
      await expect(monitorCard).toBeVisible();

      // The URL field must not contain an IP:port pattern like 100.99.23.57:2375
      await expect(monitorCard).not.toContainText(/\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}:\d+/);

      // The agent UUID must be displayed as the target
      await expect(monitorCard).toContainText(MOCK_AGENT_UUID);
    });

    await test.step('verify ORTHRUS type badge is present alongside the UUID target', async () => {
      const monitorCard = page.getByTestId('monitor-card');
      await expect(monitorCard).toContainText('ORTHRUS');
    });
  });

  test('Uptime dashboard — non-Orthrus monitor at same IP is checked independently', async ({ page }) => {
    const orthrusMonitor = { ...MOCK_ORTHRUS_MONITOR_BASE, status: 'up' };
    const tcpMonitor = { ...MOCK_TCP_MONITOR_SAME_IP, status: 'up' };
    const orthrusHeartbeat = makeHeartbeat(orthrusMonitor.id, 'up', 'Orthrus session active');
    const tcpHeartbeat = makeHeartbeat(tcpMonitor.id, 'up', 'TCP check passed');

    await setupUptimePage(page, [orthrusMonitor, tcpMonitor], {
      [orthrusMonitor.id]: [orthrusHeartbeat],
      [tcpMonitor.id]: [tcpHeartbeat],
    });

    await test.step('verify both monitor cards are rendered', async () => {
      const cards = page.getByTestId('monitor-card');
      await expect(cards).toHaveCount(2);
    });

    await test.step('verify each monitor card shows its own independent status badge', async () => {
      const orthrusCard = page.getByTestId('monitor-card').filter({ hasText: 'Remote Server (Orthrus)' });
      const tcpCard = page.getByTestId('monitor-card').filter({ hasText: 'Dockhand Service' });
      await expect(orthrusCard.getByTestId('status-badge')).toHaveAttribute('data-status', 'up');
      await expect(tcpCard.getByTestId('status-badge')).toHaveAttribute('data-status', 'up');
    });

    await test.step('verify Orthrus monitor card shows ORTHRUS type and TCP monitor card shows TCP type', async () => {
      const orthrusCard = page.getByTestId('monitor-card').filter({ hasText: 'Remote Server (Orthrus)' });
      const tcpCard = page.getByTestId('monitor-card').filter({ hasText: 'Dockhand Service' });
      await expect(orthrusCard).toContainText('ORTHRUS');
      await expect(tcpCard).toContainText('TCP');
    });
  });
});
