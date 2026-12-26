# Known gaps

In these cases koichiro reports a file as clean although it contains a defect of a class that it
checks. They are known in 0.6.1 and will be fixed. Until then, review such code by other means, for
instance with AddressSanitizer in the tests, or write it in the form given here, which is checked.

| Not reported | Example | Checked form |
|---|---|---|
| Use after free through a C++ reference to the object | `int &r = *p; free(p); r = 1;` | use `*p` instead of the reference |
| Use after free through a cast of a pointer with an offset | `free(p); *(int *)(p + 4) = 1;` | `p[4]`, with a pointer of the element's type |
| Use after free through a field of a local struct that holds a copy of the pointer | `s.f = p; free(p); *s.f = 1;` | use `p` itself |
| Leak where a `goto` leaves a statement expression (`({ … })`) past the release | `int v = ({ if (n) goto out; 1; }); free(p); out: …` | put the `goto` in a statement of its own |
| Use after free in an argument written as a pointer plus an offset | `free(p); sink(p + 8);` | `sink(&p[8])`, where `sink` has a contract |
| Pointer into an owned object given to a function that declares no contract (`UNCONTRACTED_ESCAPE` is not raised) | `sink(p + 8)`, `sink(&p[8])` | declare the contract of `sink` |

If you find another one, please report it as described in [SECURITY.md](../SECURITY.md).
