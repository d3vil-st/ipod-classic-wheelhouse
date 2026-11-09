.arm
@ upload fill-in, r0 = ctx: copy ctx[0xc] bytes from SRC+ctx[8] to ctx[0]
@ (the boot ROM advances ctx[8] by ctx[0xc] after each upload; upload 0 resets it)
cb:
  ldr r2, [r0, #12]
  ldr r3, [r0, #8]
  ldr r1, src
  add r1, r1, r3
  ldr r0, [r0]
1:
  ldr r3, [r1], #4
  str r3, [r0], #4
  subs r2, r2, #4
  bgt 1b
  mov r0, #0
  bx lr
src: .word 0x22028230
