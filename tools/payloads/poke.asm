.arm
@ data: [0..4) address, [4..8) value: store the word, answer with 0x40 bytes from the address
  ldr lr, =0x20000418
  blx lr
  ldr r1, =0x22028220
  ldr r0, [r1]
  ldr r2, [r1, #4]
  str r2, [r0]
  mov r1, #0x40
  ldr r2, =0x2000aa40
  blx r2
  ldr lr, =0x200048d4
  bx lr
.ltorg
