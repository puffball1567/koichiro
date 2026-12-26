# Measuring the execution-context check on the FreeRTOS kernel

`koichiro --safety` can be told that a function runs in an interrupt and then checks, over
everything the function calls, that it stays clear of what an interrupt may not do. This
directory measures that on real code, against a ground truth koichiro has no part in producing.

The [FreeRTOS kernel](https://github.com/FreeRTOS/FreeRTOS-Kernel) (MIT) divides its API by
where a function may be called from. The functions whose names end in `FromISR` may be called
from an interrupt service routine. The others may not: they enter a critical section the way a
task does, yield, or use the heap, and those operations of the port layer are for tasks only.
The kernel is not included here; the script takes a checkout.

```sh
git clone --depth 1 --branch V11.1.0 https://github.com/FreeRTOS/FreeRTOS-Kernel ../FreeRTOS-Kernel
go build -o . . ./cmd/koichiro-c
python3 demo/freertos/evaluate.py --kernel=../FreeRTOS-Kernel
```

## Method

The six kernel sources (`tasks.c`, `queue.c`, `timers.c`, `event_groups.c`, `stream_buffer.c`,
`list.c`) are built with the kernel's own `examples/template_configuration/FreeRTOSConfig.h`
and the headers of its POSIX port. The port's functions have no body among the sources; they
are the boundary, and the project declares them by contract:

| port operation | reached through | declared |
|---|---|---|
| `vPortEnterCritical`, `vPortExitCritical` | `taskENTER_CRITICAL()` / `taskEXIT_CRITICAL()` | tasks only |
| `vPortYield` | `portYIELD_WITHIN_API()` | tasks only, and it blocks |
| `pvPortMalloc`, `vPortFree` | the heap | tasks only (`pvPortMalloc` allocates) |
| `xPortStartScheduler`, `vPortEndScheduler`, `pxPortInitialiseStack`, `vPortThreadDying`, `vPortCancelThread`, the `vApplication…` hooks | start-up, shutdown, task creation and deletion | tasks only |
| `xPortSetInterruptMask`, `vPortClearInterruptMask` | `taskENTER_CRITICAL_FROM_ISR()` / `taskEXIT_CRITICAL_FROM_ISR()` | tasks and interrupts |
| `vPortDisableInterrupts`, `memcpy`, `memset` | `configASSERT`, copying | tasks and interrupts |

For every function the kernel exports — 132 with this configuration — koichiro is asked whether
it may run in an interrupt: the profile gives the function the context `interrupt`, which also
forbids blocking and heap allocation. Each verdict is compared with the compiler's call graph
for the same source (`gcc -fcallgraph-info` at `-O0`): a function may run in an interrupt
exactly when its call closure contains none of the task-only operations.

The runs:

- **released**: the source as released.
- **seeded faults**: one function at a time, among those the interrupt-safe functions run, is
  given a task-only operation — `vPortEnterCritical(); vPortExitCritical();` or
  `vPortYield();` — at the top of its body (20 functions, both faults: 40 variants), and every
  exported function is checked again. The ground truth is taken again from the compiler for
  each variant.

A verdict is wrong when koichiro accepts a function whose closure reaches a task-only operation,
or reports a violation in one whose closure does not.

## Result

FreeRTOS-Kernel V11.1.0, koichiro 0.3.0, libclang 14, gcc 11.4:

| run | verdicts | violations found | accepted | undecided | wrong |
|---|---:|---:|---:|---:|---:|
| released | 132 | 62 of 62 | 69 | 1 | 0 |
| seeded faults (40 variants) | 5280 | 2528 of 2528 | 2714 | 38 | 0 |

The released source agrees with the naming rule: all 20 exported functions whose names end in
`FromISR` are accepted, and the compiler's call graph finds no task-only operation in any of
them. The 62 violations are the task-level API (`xQueueReceive`, `vTaskDelay`,
`xEventGroupWaitBits`, …), each reported with the call chain to the port operation it reaches.

Over the 40 seeded variants, 48 functions that were safe for an interrupt as released stopped
being so; all 48 are among the violations found.

The undecided verdict is `vTaskSuspendAll`. It contains `portMEMORY_BARRIER()`, which this
port defines as inline assembly; koichiro does not read what assembly does and leaves the
obligation `unverified` rather than accepting it. Its closure reaches no task-only operation,
so accepting it would have been right; refusing is the designed answer. (It is undecided in 38
of the 40 seeded variants; in the other two the seeded fault is in its closure and is found.)

"Accepted" is `verified` or `conditional`. Most obligations are `conditional`: they hold under
the port contracts above, which the result lists as assumptions.

## What the project had to declare

Nothing in the kernel sources was changed or annotated. The project file names the six
sources and their include paths, the two contexts (`thread`, and `interrupt` forbidding
`block`, `wait` and `heap_allocate`), one profile that puts a function in the interrupt
context, the functions to check, and the port contracts in the table — two assumptions in
all, one for the task-only operations and one for those usable anywhere, each accepted by name.

koichiro was not changed for this measurement.

## Limits of this measurement

- One port and one configuration. On another port the same operations are reached through
  different functions, or are macros that expand to assembly, and the boundary has to be
  declared for that port.
- The measurement compares reachability: whether koichiro and the compiler agree on which
  exported functions can reach a task-only operation. That the operations in the table are
  the right ones to forbid is the FreeRTOS rule as documented, declared by the project; it is
  an assumption of every accepted result, not something measured here.
- The ground truth is static: it says a call path exists, not that it runs. `xQueueGenericSend`
  yields only when a higher-priority task is waiting; both koichiro and the call graph count it.
- The compiler's call graph has no edges for calls through function pointers. The kernel makes
  such calls — a timer's callback, a pended function — only from the bodies of its own tasks,
  which are static functions and not entry points, so no checked closure contains one. A code
  base where they are on the checked paths needs them completed, as in the
  [littlefs measurement](../littlefs/README.md).
- The seeded faults are direct: a call written at the top of a function's body.
- This covers execution contexts and the `block` effect. Protocols (resource state machines),
  stack usage and MMIO are not measured on real code here.
