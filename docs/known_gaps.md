# Known gaps

In these cases koichiro reports a file as clean although it contains a defect of a class that it
checks. They are known in 0.6.5 and will be fixed. Until then, review such code by other means, for
instance with AddressSanitizer in the tests, or write it in the form given here, which is checked.

| Not reported | Example | Checked form |
|---|---|---|
| Use after free through a C++ reference to the object | `int &r = *p; free(p); r = 1;` | use `*p` instead of the reference |

If you find another one, please report it as described in [SECURITY.md](../SECURITY.md).
