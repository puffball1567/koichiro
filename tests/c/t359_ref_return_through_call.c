/* @refcheck file */
// WHAT A FUNCTION RETURNS THROUGH A CALL. A callee this file checks for references is held to
// its own declaration: with no `@returns_into`, its result points into none of its arguments, and
// a caller returning it declares nothing either. A callee whose body is not checked and which
// declares nothing only MAY return into its arguments: REF_RETURN_UNPROVEN, naming the callee.
struct Context { int *owned; };
struct Value { int tag; union { int integer; void *ptr; } data; };

static inline struct Value new_int(struct Context *ctx, int n)
{
    (void)&ctx;
    return (struct Value){.tag = 0, .data = {.integer = n}};
}
struct Value wrap(struct Context *ctx, int n) { return new_int(ctx, n); }

// @returns_into(ctx)
int *owned_of(struct Context *ctx) { return ctx->owned; }
int *through_declared(struct Context *ctx) { return owned_of(ctx); }   //EXPECT REF_RETURN_UNDECLARED

// @returns_into()
int *lies(struct Context *ctx) { return ctx->owned; }   //EXPECT REF_RETURN_UNDECLARED

extern struct Value made_elsewhere(struct Context *ctx, int n);
struct Value through_unchecked(struct Context *ctx, int n) { return made_elsewhere(ctx, n); }   //EXPECT REF_RETURN_UNPROVEN
// @returns_into()
extern struct Value declared_elsewhere(struct Context *ctx, int n);
struct Value through_contract(struct Context *ctx, int n) { return declared_elsewhere(ctx, n); }
