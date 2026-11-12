# Boot ROM payloads for the cursor decrypt

ARM sources of the payloads in `internal/device/decrypt_cursor.go`, run on
an iPod classic in DFU through the wInd3x exploit (the trigger jumps to
0x220284a8, `PrefixLen` bytes into the DFU buffer at 0x22028220).

| File | Go variable | What it does |
|---|---|---|
| `cursor_fill_in.asm` | `cursorFillIn` | the upload fill-in: copies the next 64 bytes of the DFU buffer to its start |
| `cursor_install.asm` | `cursorInstallLoad` | copies the fill-in to 0x2203d900 and hooks it at g+0x24 |
| `cursor_batch.asm` | `cursorBatchPayload` | decrypts the batch's two spans in place, waiting for the AES engine after each |
| `plain_dfu.asm` | `plainDFUPayload` | restores g+0x24..0x38 and string descriptor 2 (plain DFU) |
| `peek.asm` | `peekPayload` | answers with 64 bytes of memory |
| `poke.asm` | `pokePayload` | writes one word |

Assemble each with the ARM toolchain and paste the bytes as hex:

```sh
arm-none-eabi-as -o x.o x.asm && arm-none-eabi-objcopy -O binary x.o x.bin && xxd -p x.bin | tr -d '\n'
```

The boot ROM addresses they call (0x20000418, 0x20001f04, 0x20001d48,
0x2000aa40, 0x200048d4) are from wInd3x's dump of an iPod classic 2009;
`romKnown` checks the ROM before they run, against SHA-256 hashes of
three 64-byte spans (no ROM bytes are kept in the source).
