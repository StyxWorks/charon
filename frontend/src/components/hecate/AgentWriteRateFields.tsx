import { useTranslation } from 'react-i18next';

import { WRITE_RATE_LIMITS } from '../../api/orthrus';
import { Button } from '../ui/Button';
import { Input } from '../ui/Input';
import { parseWriteRateInput, type WriteRateBounds } from './writeRateLimit';

/** Id of the rule-of-thumb paragraph, referenced by each input's aria-describedby. */
const HELP_ID = 'write-rate-help';

interface AgentWriteRateFieldsProps {
  burstText: string;
  perMinuteText: string;
  onBurstChange: (text: string) => void;
  onPerMinuteChange: (text: string) => void;
  onReset: () => void;
  disabled: boolean;
}

interface RateInputProps {
  id: string;
  label: string;
  value: string;
  bounds: WriteRateBounds;
  onChange: (text: string) => void;
  disabled: boolean;
}

/** One numeric input with its range hint and inline error, wired with aria-describedby and aria-invalid. */
function RateInput({ id, label, value, bounds, onChange, disabled }: RateInputProps) {
  const { t } = useTranslation();
  const invalid = parseWriteRateInput(value, bounds) === null;
  const errorId = `${id}-error`;
  const rangeId = `${id}-range`;

  return (
    <div className="space-y-1.5">
      <div className="flex items-center gap-3">
        <label htmlFor={id} className="w-40 text-sm text-content-primary">
          {label}
        </label>
        <Input
          id={id}
          type="number"
          min={bounds.min}
          max={bounds.max}
          step={1}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          disabled={disabled}
          aria-invalid={invalid}
          aria-describedby={invalid ? `${rangeId} ${HELP_ID} ${errorId}` : `${rangeId} ${HELP_ID}`}
          className="w-24"
        />
        <span id={rangeId} className="text-xs text-content-muted">
          {t('hecate.writeMode.rateRange', { min: bounds.min, max: bounds.max })}
        </span>
      </div>
      {invalid && (
        <p id={errorId} role="alert" className="text-xs text-destructive">
          {t('hecate.writeMode.rateInvalid', { min: bounds.min, max: bounds.max })}
        </p>
      )}
    </div>
  );
}

/**
 * The write request limit section of the write access dialog: burst and per-minute inputs, the
 * rule of thumb for choosing them, and a reset to the defaults. Reset only changes the form; the
 * dialog's Save is what stores the values.
 */
export function AgentWriteRateFields({
  burstText,
  perMinuteText,
  onBurstChange,
  onPerMinuteChange,
  onReset,
  disabled,
}: AgentWriteRateFieldsProps) {
  const { t } = useTranslation();

  return (
    <fieldset className="space-y-3">
      <legend className="text-sm font-medium text-content-primary">
        {t('hecate.writeMode.rateHeading')}
      </legend>
      <RateInput
        id="write-rate-burst"
        label={t('hecate.writeMode.rateBurstLabel')}
        value={burstText}
        bounds={WRITE_RATE_LIMITS.burst}
        onChange={onBurstChange}
        disabled={disabled}
      />
      <RateInput
        id="write-rate-per-minute"
        label={t('hecate.writeMode.ratePerMinuteLabel')}
        value={perMinuteText}
        bounds={WRITE_RATE_LIMITS.perMinute}
        onChange={onPerMinuteChange}
        disabled={disabled}
      />
      <div className="flex items-end justify-between gap-3">
        <p id={HELP_ID} className="text-xs text-content-muted">
          {t('hecate.writeMode.rateHelp')}
        </p>
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={onReset}
          disabled={disabled}
          className="shrink-0"
        >
          {t('hecate.writeMode.rateReset')}
        </Button>
      </div>
    </fieldset>
  );
}
