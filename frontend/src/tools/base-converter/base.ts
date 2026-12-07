// Whole numbers in any base from 2 to 36, with BigInt so size is no limit.
// Pure functions, no React: parsing, formatting, bits and worked steps.

export const DIGITS = '0123456789abcdefghijklmnopqrstuvwxyz'
export const MIN_BASE = 2
export const MAX_BASE = 36
/** Longer input is refused, so one huge paste can't freeze the page. */
export const MAX_DIGITS = 1024

export const BASE_NAMES: Record<number, string> = {
  2: 'binary',
  8: 'octal',
  10: 'decimal',
  16: 'hexadecimal',
}

export function baseName(base: number): string {
  return BASE_NAMES[base] ?? `base ${base}`
}

const PREFIX_BASE: Record<string, number> = { x: 16, o: 8, b: 2 }
const PREFIX_OF: Record<number, string> = { 16: '0x', 8: '0o', 2: '0b' }
// Characters skipped between digits: "1 000", "1_000", "1,000", "1'000".
const SEPARATORS = new Set([' ', '\t', '\n', '\r', '_', ',', "'", ' ', ' '])

export type ParseResult =
  | {
      ok: true
      /** null when there is nothing to convert yet (empty, or only a sign or prefix). */
      value: bigint | null
      /** The base the digits were read in: differs from the row's when a prefix said so. */
      readAs: number
    }
  | { ok: false; message: string }

/** Which digits a base allows, in words: "0 and 1", "0–9 and a–f". */
export function allowedDigits(base: number): string {
  if (base === 2) return '0 and 1'
  if (base <= 10) return `0–${base - 1}`
  if (base === 11) return '0–9 and a'
  return `0–9 and a–${DIGITS[base - 1]}`
}

function digitValue(ch: string): number {
  return DIGITS.indexOf(ch.toLowerCase())
}

/**
 * Reads `text` as a whole number in `base`. Separators, a sign, upper or
 * lower case and a `0x` / `0o` / `0b` prefix (or `#` for hex) are accepted.
 * A prefix whose letter isn't a digit of `base` switches the base: `0xff`
 * typed as decimal is read as hex.
 */
export function parseNumber(text: string, base: number): ParseResult {
  const chars = [...text]
  let i = 0
  const skipSpace = () => {
    while (i < chars.length && SEPARATORS.has(chars[i]) && chars[i] !== ',') i++
  }

  skipSpace()
  let negative = false
  if (chars[i] === '-' || chars[i] === '+' || chars[i] === '−') {
    negative = chars[i] !== '+'
    i++
    skipSpace()
  }

  let readAs = base
  if (chars[i] === '0' && chars[i + 1] !== undefined) {
    const letter = chars[i + 1].toLowerCase()
    const prefixBase = PREFIX_BASE[letter]
    // "0b" in hex is the digits 0 and b, not a prefix; only a letter that
    // can't be a digit here (or that names this very base) is one.
    if (prefixBase !== undefined && (prefixBase === base || digitValue(letter) >= base)) {
      readAs = prefixBase
      i += 2
    }
  } else if (chars[i] === '#' && base === 16) {
    i++
  }

  let digits = ''
  for (; i < chars.length; i++) {
    const ch = chars[i]
    if (SEPARATORS.has(ch)) continue
    const position = i + 1
    if (ch === '.') {
      return { ok: false, message: `Whole numbers only: the "." at character ${position} starts a fraction.` }
    }
    if (ch === '-' || ch === '+') {
      return { ok: false, message: `A sign can only go at the start, not at character ${position}.` }
    }
    const d = digitValue(ch)
    if (d < 0 || d >= readAs) {
      return {
        ok: false,
        message: `"${ch}" at character ${position} isn't a ${baseName(readAs)} digit: use ${allowedDigits(readAs)}.`,
      }
    }
    digits += ch.toLowerCase()
  }

  if (digits.length > MAX_DIGITS) {
    return { ok: false, message: `That's ${digits.length.toLocaleString('en-US')} digits; up to ${MAX_DIGITS.toLocaleString('en-US')} work here.` }
  }
  if (digits === '') return { ok: true, value: null, readAs }

  const magnitude = digitsToBigInt(digits, readAs)
  return { ok: true, value: negative ? -magnitude : magnitude, readAs }
}

function digitsToBigInt(digits: string, base: number): bigint {
  // BigInt() reads these bases natively, which is much faster than a loop.
  if (base === 10) return BigInt(digits)
  if (PREFIX_OF[base]) return BigInt(PREFIX_OF[base] + digits)
  const b = BigInt(base)
  let n = 0n
  for (const ch of digits) n = n * b + BigInt(digitValue(ch))
  return n
}

export interface FormatOptions {
  group: boolean
  prefix: boolean
  upper: boolean
}

const GROUP_SIZE: Record<number, number> = { 2: 4, 8: 3, 10: 3, 16: 4 }

/** Splits digits into groups of `size` from the right. */
function groupDigits(digits: string, size: number, separator: string): string {
  const head = digits.length % size
  const parts = head ? [digits.slice(0, head)] : []
  for (let i = head; i < digits.length; i += size) parts.push(digits.slice(i, i + size))
  return parts.join(separator)
}

export function formatNumber(value: bigint, base: number, opts: FormatOptions): string {
  const negative = value < 0n
  let digits = (negative ? -value : value).toString(base)
  if (opts.upper) digits = digits.toUpperCase()
  const size = GROUP_SIZE[base]
  if (opts.group && size) digits = groupDigits(digits, size, base === 10 ? ',' : ' ')
  const prefix = opts.prefix ? (PREFIX_OF[base] ?? '') : ''
  return `${negative ? '-' : ''}${prefix}${digits}`
}

/** How many digits `value` has in `base`, without the sign. */
export function digitCount(value: bigint, base: number): number {
  return (value < 0n ? -value : value).toString(base).length
}

// Bits

export const WIDTHS = [8, 16, 32, 64] as const
export type Width = (typeof WIDTHS)[number]

/** Whether `value` fits in `width` bits: unsigned if it's ≥ 0, two's complement if negative. */
export function fitsWidth(value: bigint, width: number): boolean {
  if (value >= 0n) return value < 1n << BigInt(width)
  return value >= -(1n << BigInt(width - 1))
}

/** The smallest standard width that holds `value`, or null past 64 bits. */
export function autoWidth(value: bigint): Width | null {
  return WIDTHS.find((w) => fitsWidth(value, w)) ?? null
}

/** Bits needed for `value`: its length in binary, plus a sign bit when negative. */
export function bitsNeeded(value: bigint): number {
  if (value >= 0n) return value === 0n ? 1 : value.toString(2).length
  return (-value - 1n).toString(2).length + 1
}

/** The low `width` bits of `value` as an unsigned number (two's complement for negatives). */
export function toBits(value: bigint, width: number): bigint {
  return BigInt.asUintN(width, value)
}

/** Reads `bits` back: as a signed (two's complement) number if `signed`, else unsigned. */
export function fromBits(bits: bigint, width: number, signed: boolean): bigint {
  return signed ? BigInt.asIntN(width, bits) : BigInt.asUintN(width, bits)
}

// Worked steps for "How it works"

export interface PlaceStep {
  digit: string
  digitValue: number
  power: number
  place: bigint
  product: bigint
}

/** Each digit times its place value, most significant first; null when too long to show. */
export function placeSteps(value: bigint, base: number, maxDigits = 16): PlaceStep[] | null {
  const digits = (value < 0n ? -value : value).toString(base)
  if (digits.length > maxDigits) return null
  const b = BigInt(base)
  return [...digits].map((digit, i) => {
    const power = digits.length - 1 - i
    const place = b ** BigInt(power)
    const dv = digitValue(digit)
    return { digit: digit.toUpperCase(), digitValue: dv, power, place, product: BigInt(dv) * place }
  })
}

export interface DivisionStep {
  dividend: bigint
  quotient: bigint
  remainder: number
}

/** Repeated division of |value| by `base` until it reaches 0; null when too long to show. */
export function divisionSteps(value: bigint, base: number, maxSteps = 32): DivisionStep[] | null {
  let n = value < 0n ? -value : value
  const b = BigInt(base)
  const steps: DivisionStep[] = []
  do {
    if (steps.length === maxSteps) return null
    steps.push({ dividend: n, quotient: n / b, remainder: Number(n % b) })
    n /= b
  } while (n > 0n)
  return steps
}

export function digitChar(d: number): string {
  return DIGITS[d].toUpperCase()
}
