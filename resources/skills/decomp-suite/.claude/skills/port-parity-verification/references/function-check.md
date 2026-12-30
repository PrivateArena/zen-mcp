# Function check: does the ported C still do what the original did?

A matched function produces the right bytes with the *original* compiler. The port uses another compiler, another CPU, and
usually another pointer size. This check runs the original machine code and the ported C on the same inputs, and
compares what each one did.

The method comes from PortPipeline's per-function judge (MIT, `docs/PROOF_GATES.md`), which checks machine-translated C in
a 32-bit build. Using it on a matched decompilation, and then on a 64-bit port, is this skill's adaptation. **Try it on about ten functions before building it out**, and record what worked in the project's `AGENTS.md`.

## What is compared

- the return value, in the register the calling convention uses;
- every byte written outside the function's own stack frame;
- every call it makes, in order, with its arguments;
- floats bit for bit. A close result is reported apart, with its cause.

Calls to other functions are replaced on both sides by the same mock. The mock records the arguments and returns a value
chosen by the test. For a pointer argument, it also records the bytes behind it at the moment of the call. Each function is
then judged alone.

## Parts

Write these in C.

1. **Original side:** a CPU emulator library loaded with the retail binary. Unicorn has a C API and covers MIPS, PowerPC,
   ARM, x86 and 68000. It does not cover SH-2 or SH-4. Console-specific instructions (PS1 GTE, PS2 multimedia and vector
   instructions, GameCube paired singles, Xbox 360 VMX128) need checking before you rely on it. Where it falls short, use
   the reference emulator's debugger, or leave out the functions that use those instructions.
2. **Ported side:** the port's object files, built with the port's flags, called through a small generated wrapper.
3. **Inputs:** test vectors made from a seed. Record the seed, so that every failure repeats.
4. **Comparer:** prints the first difference by field name, using the matched source's struct layouts.

Fill the stack and unused registers with a fixed pattern before each run. A function that reads a value it never set then
fails the same way every time.

## Pointers and byte order

This decides how much can be checked.

| case | approach |
|---|---|
| takes and returns plain numbers | works in any build |
| little-endian console (PS1, PS2, PSP, Dreamcast, Xbox, DS, GBA) | build a **32-bit** version of the ported code as a test stage, and map the console's RAM image at its original addresses, so that pointers mean the same on both sides |
| big-endian console (N64, Saturn, GameCube, Wii, PS3, Xbox 360) | generate functions from the struct layouts that build each input in host form and write each output back in console form |
| 64-bit port with structs that hold pointers | use the same generated conversion, or check the 32-bit build here and leave the 64-bit one to lockstep |

For the mapped case, reserve the address range first, before any large allocation. A 32-bit Windows program needs
`/LARGEADDRESSAWARE` for addresses above 2 GB.

If the 32-bit stage costs more than it finds, drop it: check the functions that work in any build, and rely on steps 4 to 7
of the skill for the rest.

## Choosing inputs

Random numbers alone miss most faults. For each function add:

- every constant it compares against, plus one below and one above. For floats, the next value down and up;
- zero, negative zero, one, minus one, the largest and smallest values of the type;
- floats that don't fit the integer they are converted to, very large and very small floats, NaN and infinity if the
  original can receive them;
- mocked results that are ordinary floats when the callee returns a float. Small integers read as floats are all nearly
  zero, and hide faults;
- real inputs recorded from the emulator during play.

Drop an input the original itself cannot handle, such as a wild pointer. That is a bad input, not a failed function.

## When is a pass worth something?

- **Coverage:** count the original's basic blocks that the inputs reached. Aim for at least 90%, or all but one in a small
  function. Below that, report "low coverage", not a pass, and name the blocks not reached.
- **Planted faults:** change one thing in the C (`<` to `<=`, `+` to `-`, a constant by one, a store removed) and run again.
  The check must fail. Do this for a sample of functions. If many changes survive, the inputs are too weak.
- **Build failures are not caught faults.** Count them apart.
- When you change the checker itself, run the same planted faults through the old and new versions. No fault that used to
  be caught may be lost.

## Usual causes of a failure

| symptom | cause | fix |
|---|---|---|
| comparisons with characters above 127 differ | `char` is unsigned on many console compilers and signed on x86 | explicit `signed char` / `unsigned char`, or the compiler's flag |
| fine on Windows, wrong on Linux | `long` is 4 bytes on 64-bit Windows and 8 on 64-bit Linux | fixed-width types |
| a loop never ends or a check disappears at high optimisation | signed overflow assumed impossible | `-fwrapv`, or unsigned arithmetic |
| shifts by 32 or more differ | MIPS and x86 use the low 5 bits of the count. PowerPC gives 0 for 32 to 63 | write the original's result out |
| large float to integer differs | x86 gives `0x80000000`. PowerPC and the PS2 clamp to the limits | clamp explicitly |
| last bit of a float differs | fused multiply-add, or x87 precision | `-ffp-contract=off`, `fma()` where the original fused, SSE maths |
| reciprocal or square-root estimates differ | the CPU's own lookup tables | reproduce the table where gameplay depends on it |
| PS2 float maths differs in extreme cases | the PS2 has no NaN or infinity, and rounds toward zero | handle the cases the game reaches |
| calls happen in another order | argument evaluation order | separate statements, in the original's order |
| fields hold each other's bits | bitfields are laid out from the other end on big-endian compilers | explicit masks and shifts |
| crash on integer division by zero | x86 traps. The original CPU may return a value | reproduce the original's result |
| result changes from run to run | a local read before it was set | find what the original's stack or register held |
| wrong value after a cast between pointer types | the optimiser assumes types don't alias | `-fno-strict-aliasing`, or `memcpy` |

Fix the port's copy. If the matched source itself is ambiguous, keep the byte-matched version as it is, and make the port's
change where both builds stay correct.

## What this cannot show

- Faults between functions: order, timing, threads, shared state.
- Wrong names. A function can pass with a completely misleading name.
- Anything about functions that talk to hardware. Those belong to steps 4 to 7 of the skill.
