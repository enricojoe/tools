import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Icon } from '../../components/Icon'
import { useStoredState } from '../../layout/useStoredState'
import {
  MAX_BASE,
  MIN_BASE,
  WIDTHS,
  autoWidth,
  baseName,
  bitsNeeded,
  digitChar,
  digitCount,
  divisionSteps,
  fitsWidth,
  formatNumber,
  fromBits,
  parseNumber,
  placeSteps,
  toBits,
  type FormatOptions,
  type Width,
} from './base'
import './BaseConverterTool.css'

type RowId = 'bin' | 'oct' | 'dec' | 'hex' | 'custom'

interface Row {
  id: RowId
  base: number
  name: string
}

interface Options extends FormatOptions {
  customBase: number
  width: Width | 'auto'
}

interface Input {
  row: RowId
  text: string
}

const DEFAULT_OPTIONS: Options = { group: true, prefix: false, upper: true, customBase: 36, width: 'auto' }
const DEFAULT_INPUT: Input = { row: 'dec', text: '255' }

const EXAMPLES: { label: string; input: Input }[] = [
  { label: '255', input: { row: 'dec', text: '255' } },
  { label: '0xDEADBEEF', input: { row: 'hex', text: 'DEADBEEF' } },
  { label: '0b1010', input: { row: 'bin', text: '1010' } },
  { label: '0o755', input: { row: 'oct', text: '755' } },
  { label: '-128', input: { row: 'dec', text: '-128' } },
  { label: '2⁶⁴', input: { row: 'dec', text: (1n << 64n).toString() } },
]

const STEP_TARGETS = [2, 8, 16]
const CUSTOM_BASES = Array.from({ length: MAX_BASE - MIN_BASE + 1 }, (_, i) => i + MIN_BASE)

function rowsFor(customBase: number): Row[] {
  return [
    { id: 'bin', base: 2, name: 'Binary' },
    { id: 'oct', base: 8, name: 'Octal' },
    { id: 'dec', base: 10, name: 'Decimal' },
    { id: 'hex', base: 16, name: 'Hex' },
    { id: 'custom', base: customBase, name: 'Base' },
  ]
}

function baseOf(row: RowId, customBase: number): number {
  return rowsFor(customBase).find((r) => r.id === row)!.base
}

function plural(n: number, word: string): string {
  return `${n.toLocaleString('en-US')} ${word}${n === 1 ? '' : 's'}`
}

export default function BaseConverterTool() {
  const [opts, setOpts] = useStoredState<Options>('base-converter:options', DEFAULT_OPTIONS)
  const [input, setInput] = useStoredState<Input>('base-converter:input', DEFAULT_INPUT)
  const rows = rowsFor(opts.customBase)
  const parsed = useMemo(() => parseNumber(input.text, baseOf(input.row, opts.customBase)), [input, opts.customBase])
  // The last number that parsed, so the other rows keep it while one has a typo.
  const [value, setValue] = useState<bigint | null>(() => (parsed.ok ? parsed.value : null))
  // Auto width never drops below this while bits are being clicked, so the board doesn't jump.
  const [widthFloor, setWidthFloor] = useState<number>(8)
  const [stepBase, setStepBase] = useStoredState<number>('base-converter:step-base', 2)
  const [copied, setCopied] = useState<RowId | null>(null)
  const [copyFailed, setCopyFailed] = useState(false)
  const copyTimer = useRef<number | undefined>(undefined)
  const ids = useId()

  useEffect(() => () => window.clearTimeout(copyTimer.current), [])

  function edit(row: RowId, text: string, customBase = opts.customBase) {
    setInput({ row, text })
    setWidthFloor(8)
    const r = parseNumber(text, baseOf(row, customBase))
    if (r.ok) setValue(r.value)
  }

  /** Sets the number from the bits board, keeping the row being edited. */
  function setFromBits(next: bigint, width: number) {
    setValue(next)
    setWidthFloor(width)
    setInput({ row: input.row, text: formatNumber(next, baseOf(input.row, opts.customBase), opts) })
  }

  function changeCustomBase(base: number) {
    setOpts({ ...opts, customBase: base })
    // Typing in the custom row means its digits are read again in the new base.
    if (input.row === 'custom') edit('custom', input.text, base)
  }

  function toggleOption(key: 'group' | 'prefix' | 'upper') {
    setOpts({ ...opts, [key]: !opts[key] })
  }

  async function copy(row: RowId, text: string) {
    try {
      await navigator.clipboard.writeText(text)
      setCopyFailed(false)
      setCopied(row)
      window.clearTimeout(copyTimer.current)
      copyTimer.current = window.setTimeout(() => setCopied(null), 1500)
    } catch {
      setCopyFailed(true)
    }
  }

  const activeBase = baseOf(input.row, opts.customBase)
  const stale = !parsed.ok
  const readAsNote = parsed.ok && parsed.value !== null && parsed.readAs !== activeBase ? parsed.readAs : null

  return (
    <div className="bc-tool">
      <section className="card bc-numbers" aria-label="Number in every base">
        <div className="bc-toolbar">
          <div role="group" aria-label="Display options" className="bc-chips">
            <button type="button" className="bc-chip" aria-pressed={opts.group} onClick={() => toggleOption('group')}>
              Group digits
            </button>
            <button type="button" className="bc-chip" aria-pressed={opts.prefix} onClick={() => toggleOption('prefix')}>
              0x 0b 0o
            </button>
            <button type="button" className="bc-chip" aria-pressed={opts.upper} onClick={() => toggleOption('upper')}>
              ABC
            </button>
          </div>
          <button
            type="button"
            className="btn btn-secondary bc-clear"
            onClick={() => edit(input.row, '')}
            disabled={input.text === ''}
          >
            <Icon name="trash" size={18} />
            Clear
          </button>
        </div>

        <ul className="bc-rows">
          {rows.map((row) => {
            const active = row.id === input.row
            const text = active ? input.text : value === null ? '' : formatNumber(value, row.base, opts)
            const errorId = `${ids}-${row.id}-error`
            const shown = active ? (parsed.ok ? parsed.value : null) : value
            return (
              <li key={row.id} className="bc-row" data-row={row.id} data-active={active} data-stale={!active && stale}>
                <div className="bc-tag">
                  {row.id === 'custom' ? (
                    <select
                      className="bc-base-select"
                      value={opts.customBase}
                      onChange={(e) => changeCustomBase(Number(e.target.value))}
                      aria-label="Custom base"
                    >
                      {CUSTOM_BASES.map((b) => (
                        <option key={b} value={b}>
                          {b}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <span className="bc-tag-base" aria-hidden="true">
                      {row.base}
                    </span>
                  )}
                  <label htmlFor={`${ids}-${row.id}`} className="bc-tag-name">
                    {row.id === 'custom' ? `Base ${row.base}` : row.name}
                  </label>
                </div>
                <div className="bc-field">
                  <input
                    id={`${ids}-${row.id}`}
                    className="bc-input"
                    value={text}
                    onChange={(e) => edit(row.id, e.target.value)}
                    placeholder={active ? `Type a ${baseName(row.base)} number` : ''}
                    spellCheck={false}
                    autoComplete="off"
                    autoCapitalize="off"
                    aria-invalid={active && !parsed.ok}
                    aria-describedby={active && !parsed.ok ? errorId : undefined}
                  />
                  {active && !parsed.ok && (
                    <p id={errorId} className="bc-error" role="alert">
                      {parsed.message}
                    </p>
                  )}
                  {active && readAsNote !== null && (
                    <p className="bc-note" role="status">
                      Read as {baseName(readAsNote)} because of the prefix.
                    </p>
                  )}
                </div>
                <div className="bc-row-side">
                  <button
                    type="button"
                    className="bc-copy"
                    onClick={() => copy(row.id, text)}
                    disabled={shown === null || (active && !parsed.ok)}
                    aria-label={`Copy ${row.id === 'custom' ? `base ${row.base}` : row.name.toLowerCase()}`}
                  >
                    <Icon name={copied === row.id ? 'check' : 'copy'} size={16} />
                    {copied === row.id ? 'Copied!' : 'Copy'}
                  </button>
                  <span className="bc-count">
                    {shown === null ? ' ' : plural(digitCount(shown, active && readAsNote !== null ? readAsNote : row.base), 'digit')}
                  </span>
                </div>
              </li>
            )
          })}
        </ul>

        {copyFailed && (
          <p className="error" role="alert">
            Couldn't copy automatically. Select the text and copy it by hand.
          </p>
        )}

        <div className="bc-examples">
          <span className="bc-examples-label">Try</span>
          {EXAMPLES.map((ex) => (
            <button
              key={ex.label}
              type="button"
              className="bc-example"
              onClick={() => edit(ex.input.row, ex.input.text)}
            >
              {ex.label}
            </button>
          ))}
        </div>
        <p className="hint">
          Type in any row. Spaces, commas and underscores between digits are fine, and a 0x, 0o or 0b prefix
          switches the base. Whole numbers of any size; worked out in your browser.
        </p>
        <p className="sr-only" role="status">
          {copied ? 'Copied' : ''}
        </p>
      </section>

      <div className="bc-side">
        <BitsBoard
          value={value}
          width={opts.width}
          widthFloor={widthFloor}
          onWidth={(width) => setOpts({ ...opts, width })}
          onChange={setFromBits}
        />
        <HowItWorks
          value={value}
          base={readAsNote ?? activeBase}
          stepBase={stepBase}
          onStepBase={setStepBase}
        />
      </div>
    </div>
  )
}

interface BitsBoardProps {
  value: bigint | null
  width: Width | 'auto'
  widthFloor: number
  onWidth: (width: Width | 'auto') => void
  onChange: (value: bigint, width: number) => void
}

function BitsBoard({ value, width, widthFloor, onWidth, onChange }: BitsBoardProps) {
  const titleId = useId()
  const fitted = value === null ? null : autoWidth(value)
  const w: number | null =
    width === 'auto' ? (fitted === null ? null : Math.max(fitted, widthFloor)) : width
  const overflow = value !== null && w !== null && !fitsWidth(value, w)
  const bits = value !== null && w !== null ? toBits(value, w) : null
  const signed = value !== null && value < 0n

  function set(next: bigint) {
    if (w === null) return
    onChange(fromBits(next, w, signed), w)
  }

  return (
    <section className="card bc-bits" aria-labelledby={titleId}>
      <div className="bc-bits-head">
        <h2 id={titleId} className="bc-title">
          Bits
        </h2>
        <div role="group" aria-label="Bit width" className="bc-chips">
          {(['auto', ...WIDTHS] as const).map((wd) => (
            <button key={wd} type="button" className="bc-chip" aria-pressed={width === wd} onClick={() => onWidth(wd)}>
              {wd === 'auto' ? 'Auto' : wd}
            </button>
          ))}
        </div>
      </div>

      {value === null ? (
        <p className="bc-empty">Type a number to see its bits.</p>
      ) : w === null ? (
        <p className="bc-empty">
          That's {plural(bitsNeeded(value), 'bit')}, more than 64, so it's only shown in the rows.
        </p>
      ) : (
        <>
          <p className="bc-bits-sub">
            Needs {plural(bitsNeeded(value), 'bit')}
            {signed ? ' with the sign bit' : ''} · shown as {w}-bit
            {signed ? " two's complement" : ''}
          </p>
          {overflow && (
            <p className="bc-warn" role="status">
              Doesn't fit in {w} bits: showing only the low {w}. Pick a wider size to click the bits.
            </p>
          )}
          <BitCells bits={bits!} width={w} disabled={overflow} onToggle={(i) => set(bits! ^ (1n << BigInt(i)))} />
          <dl className="bc-readout">
            <div>
              <dt>Unsigned</dt>
              <dd>{fromBits(bits!, w, false).toLocaleString('en-US')}</dd>
            </div>
            <div>
              <dt>Signed</dt>
              <dd>{fromBits(bits!, w, true).toLocaleString('en-US')}</dd>
            </div>
            <div>
              <dt>Hex</dt>
              <dd>0x{bits!.toString(16).toUpperCase().padStart(w / 4, '0')}</dd>
            </div>
          </dl>
          <div className="bc-ops" role="group" aria-label="Bit operations">
            <button
              type="button"
              className="bc-op"
              disabled={overflow}
              onClick={() => set(BigInt.asUintN(w, bits! << 1n))}
            >
              ≪ Shift left
            </button>
            <button type="button" className="bc-op" disabled={overflow} onClick={() => set(bits! >> 1n)}>
              Shift right ≫
            </button>
            <button
              type="button"
              className="bc-op"
              disabled={overflow}
              onClick={() => set(BigInt.asUintN(w, ~bits!))}
            >
              NOT (flip all)
            </button>
          </div>
          <p className="hint">
            Click a bit to flip it. {signed ? "The number is negative, so the bits are read as two's complement." : ''}
          </p>
        </>
      )}
    </section>
  )
}

function BitCells({
  bits,
  width,
  disabled,
  onToggle,
}: {
  bits: bigint
  width: number
  disabled: boolean
  onToggle: (index: number) => void
}) {
  const bytes = Array.from({ length: width / 8 }, (_, i) => width / 8 - 1 - i)
  return (
    <div className="bc-cells">
      {bytes.map((byte) => (
        <div key={byte} className="bc-byte">
          <span className="bc-byte-index" aria-hidden="true">
            {byte * 8 + 7}
          </span>
          <div className="bc-byte-nibbles">
            {[1, 0].map((half) => {
              const low = byte * 8 + half * 4
              const nibble = Number((bits >> BigInt(low)) & 0xfn)
              return (
                <div key={half} className="bc-nibble">
                  <div className="bc-nibble-bits">
                    {[3, 2, 1, 0].map((k) => {
                      const i = low + k
                      const on = ((bits >> BigInt(i)) & 1n) === 1n
                      return (
                        <button
                          key={i}
                          type="button"
                          className="bc-bit"
                          aria-pressed={on}
                          aria-label={`Bit ${i}`}
                          disabled={disabled}
                          onClick={() => onToggle(i)}
                        >
                          {on ? 1 : 0}
                        </button>
                      )
                    })}
                  </div>
                  <span className="bc-nibble-hex" aria-hidden="true">
                    {digitChar(nibble)}
                  </span>
                </div>
              )
            })}
          </div>
        </div>
      ))}
    </div>
  )
}

function HowItWorks({
  value,
  base,
  stepBase,
  onStepBase,
}: {
  value: bigint | null
  base: number
  stepBase: number
  onStepBase: (base: number) => void
}) {
  const fromDecimal = base === 10
  const places = value !== null && !fromDecimal ? placeSteps(value, base) : null
  const divisions = value !== null && fromDecimal ? divisionSteps(value, stepBase) : null
  const negative = value !== null && value < 0n
  const magnitude = value === null ? 0n : negative ? -value : value

  return (
    <details className="card bc-how">
      <summary className="bc-title">How it works</summary>
      {value === null ? (
        <p className="bc-empty">Type a number to see it worked out.</p>
      ) : fromDecimal ? (
        <div className="bc-how-body">
          <div className="bc-how-head">
            <p>Decimal to</p>
            <div role="group" aria-label="Show the steps for" className="bc-chips">
              {STEP_TARGETS.map((b) => (
                <button key={b} type="button" className="bc-chip" aria-pressed={stepBase === b} onClick={() => onStepBase(b)}>
                  {baseName(b)}
                </button>
              ))}
            </div>
          </div>
          {divisions === null ? (
            <p className="bc-empty">That one's too long to show step by step; try a smaller number.</p>
          ) : (
            <>
              <p className="hint">Divide by {stepBase} until you reach 0; the remainders are the digits.</p>
              <ol className="bc-steps">
                {divisions.map((s, i) => (
                  <li key={i}>
                    <span>
                      {s.dividend.toLocaleString('en-US')} ÷ {stepBase} = {s.quotient.toLocaleString('en-US')}
                    </span>
                    <span className="bc-step-digit">
                      remainder <b>{digitChar(s.remainder)}</b>
                    </span>
                  </li>
                ))}
              </ol>
              <p className="bc-how-result">
                Read the remainders bottom to top: <b>{negative ? '-' : ''}{magnitude.toString(stepBase).toUpperCase()}</b>
              </p>
            </>
          )}
        </div>
      ) : places === null ? (
        <p className="bc-empty">That one's too long to show step by step; try a shorter number.</p>
      ) : (
        <div className="bc-how-body">
          <p className="hint">
            Each {baseName(base)} digit is worth its value times {base} to the power of its place, counted from 0 on
            the right. Add them up for decimal.
          </p>
          <ol className="bc-steps">
            {places.map((s) => (
              <li key={s.power}>
                <span>
                  <b>{s.digit}</b>
                  {s.digitValue >= 10 ? ` (${s.digitValue})` : ''} × {base}
                  <sup>{s.power}</sup>
                </span>
                <span className="bc-step-digit">
                  {s.digitValue} × {s.place.toLocaleString('en-US')} = {s.product.toLocaleString('en-US')}
                </span>
              </li>
            ))}
          </ol>
          <p className="bc-how-result">
            Total: <b>{value.toLocaleString('en-US')}</b>
            {negative ? ' (the minus sign comes along)' : ''}
          </p>
        </div>
      )}
    </details>
  )
}
