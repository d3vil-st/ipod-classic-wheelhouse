.arm
@ two spans, each decrypted in place, waiting for the AES engine after each:
@ [0x000,0x280) = IV + 0x270, [0x330,0x800) = IV + 0x4c0
  ldr lr, =0x20000418
  blx lr
  sub sp, sp, #8
  mov r5, #0
  str r5, [sp]
  str r5, [sp, #4]
  ldr r0, =0x22028220
  ldr r1, =0x280
  mov r2, #1
  mov r3, #0
  ldr lr, =0x20001f04
  blx lr
  ldr lr, =0x20001d48
  blx lr
  mov r5, #0
  str r5, [sp]
  str r5, [sp, #4]
  ldr r0, =0x22028550
  ldr r1, =0x4d0
  mov r2, #1
  mov r3, #0
  ldr lr, =0x20001f04
  blx lr
  ldr lr, =0x20001d48
  blx lr
  add sp, sp, #8
  ldr r0, =0x22028230
  mov r1, #0x40
  ldr r2, =0x2000aa40
  blx r2
  ldr lr, =0x200048d4
  bx lr
.ltorg
