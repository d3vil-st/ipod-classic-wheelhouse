.arm
.global _start
_start:
  ldr lr, =0x20000418
  blx lr
  ldr r0, =0x22028220
  ldr r0, [r0]
  mov r1, #0x40
  ldr r2, =0x2000aa40
  blx r2
  ldr lr, =0x200048d4
  bx lr
.ltorg
