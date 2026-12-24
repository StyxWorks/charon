import { describe, it, expect } from 'vitest';

import starterFixture from '../../../../../backend/internal/services/testdata/notification_template_starters.json';
import { APPRISE_TEMPLATE_PRESETS } from '../appriseSettings';
import { GENERIC_TEMPLATE_PRESETS } from '../genericTemplates';
import { PINGLET_TEMPLATE_PRESETS } from '../pingletSettings';

// The starter texts are shared with the backend, which renders each one against a large event in its own tests. This
// test fails when an editor starter drifts from the shared fixture.
describe('notification template starters', () => {
  it('match the shared fixture for generic providers', () => {
    expect({ ...GENERIC_TEMPLATE_PRESETS }).toEqual(starterFixture.generic);
  });

  it('match the shared fixture for Pinglet', () => {
    expect({ ...PINGLET_TEMPLATE_PRESETS }).toEqual(starterFixture.pinglet);
  });

  it('match the shared fixture for Apprise', () => {
    expect({ ...APPRISE_TEMPLATE_PRESETS }).toEqual(starterFixture.apprise);
  });
});
