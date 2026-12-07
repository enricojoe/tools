# Number Base Converter (frontend)

Branch: `frontend/feature/base-converter`. Frontend only: converting runs in the browser with `BigInt`, so any size of whole number works and no API is needed.

## Design

- Tool at `/tools/base-converter` (category Converters, new `numbase` icon).
- **Every base is editable:** one row each for binary (2), octal (8), decimal (10), hexadecimal (16) and a custom base (2–36, picked in the row). Type in any row and the others update; there is no From/To. The row being edited is highlighted.
- **Forgiving input** (`base.ts`, pure):
  - Spaces, `_`, `,` and `'` are ignored as digit separators; a leading `+` / `-` is allowed; letters are case-insensitive.
  - A `0x` / `0o` / `0b` prefix (and `#` in the hex row) is stripped. When the prefix letter isn't a digit of the row's base (e.g. `0xff` typed in the decimal row), the number is read in the prefix's base and a hint says so.
  - Bad input gets an error naming the character, where it is and which digits are allowed; a `.` says "whole numbers only". Only a sign or prefix (still typing) isn't an error. Over 1,024 digits is refused.
  - While a row has an error, the other rows keep the last good value, dimmed.
- **Display options** (remembered): group digits (binary and hex by 4, octal by 3, decimal by thousands with `,`), show `0b` / `0o` / `0x` prefixes, uppercase letters. Each row has Copy (copies what's shown) and a digit count.
- **Bits board:** the value as clickable bit cells (toggle a bit to change the number), grouped in nibbles with each nibble's hex digit under it and bit indexes per byte. Width chips Auto / 8 / 16 / 32 / 64; Auto picks the smallest that fits and doesn't shrink while you toggle bits. Negative numbers are shown in two's complement; the readout gives unsigned, signed and hex. Shift left, shift right and NOT within the width. Values over 64 bits, or that don't fit the chosen width, get a note instead (low bits shown, toggling off).
- **How it works** fold-out: for a non-decimal row, each digit × base^position summed to decimal; for the decimal row, repeated division by 2 / 8 / 16 with the remainders read bottom to top. Long numbers get a note instead.
- Examples to try: 255, 0xDEADBEEF, 0b1010, -128, 2^64. The last input is kept on the device.

## Plan

- [x] `src/tools/base-converter/base.ts`: parse, format, bits helpers, step-by-step tables
- [x] `BaseConverterTool.tsx` + CSS: rows, options, bits board, how it works, copy feedback, stored state
- [x] `numbase` icon; registry entry
- [x] README: tool section, Progress (Feature List); `tasks/todo.md`
- [x] Verify: run `base.ts` against sample inputs with Node, `npm run lint`, `npm run build`, the page in the dev server

## Result

Built the Number Base Converter per the design, frontend only (no API), with a new `numbase` (#) icon in the Converters category.

Verification:

- `base.ts` run with Node: prefixes in their own and other rows (`0xff` as decimal, `0b11` in hex stays hex digits, `#FF`), separators, `−` (Unicode minus), errors for a bad digit, a `.` and a sign in the middle, only-a-sign / only-a-prefix as "still typing", the 1,024-digit limit, grouping and prefixes, widths and two's complement, place-value and division steps. A 1,024-digit base-36 number parses and formats in under 1 ms.
- `npm run lint` and `npm run build` pass.
- Driven in Chrome with Playwright on the dev server: typing in hex, decimal with a `0x` prefix (note shown), a bad digit (error, other rows dimmed), -5 (two's complement 0xFB), clicking a bit, NOT, switching the custom base, 2⁶⁴ (65 bits note), 300 at 8 bits (overflow note), a reload keeping the number; no console errors. Screenshots checked in light, dark and at phone width.
