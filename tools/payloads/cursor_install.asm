.arm
@ copy 0x80 bytes of fill-in from the DNLOAD prefix to 0x2203d900, hook ctx[0x1c] (g+0x24)
  ldr lr, =0x20000418
  blx lr
  ldr r0, =0x2203d900
  ldr r1, =0x22028220
  mov r2, #0x80
1:
  ldr r3, [r1], #4
  str r3, [r0], #4
  subs r2, r2, #4
  bne 1b
  ldr r0, =0x2203fff8
  ldr r0, [r0]
  ldr r1, =0x2203d900
  str r1, [r0, #0x24]
  ldr r0, =0x2203d900
  mov r1, #0x40
  ldr r2, =0x2000aa40
  blx r2
  ldr lr, =0x200048d4
  bx lr
.ltorg
