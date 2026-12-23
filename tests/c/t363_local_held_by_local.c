// A local struct whose address is put into another local struct is shared when that one is, and
// not before: whether it got there by an assignment, an initialiser or a copy.
// @threadsafe file
typedef unsigned long pthread_t;
int pthread_create(pthread_t *t, const void *attr, void *(*run)(void *), void *arg);
int pthread_join(pthread_t t, void **result);
struct List { char **items; unsigned n; };   // @confined
struct View { struct List *list; };          // @confined
struct View *published;                      // @confined
void *run(void *arg);

unsigned initialised(void) {
  struct List a = {0};
  struct View v = { &a };
  a.n = 1;
  return v.list->n;
}
unsigned assigned(void) {
  struct List a = {0};
  struct View v;
  v.list = &a;
  a.n = 1;
  return v.list->n;
}
unsigned by_value(struct List a) {
  a.n = 1;
  return a.n;
}
void given_to_a_thread(void) {
  pthread_t t;
  struct List a = {0};
  struct View v = { &a };
  pthread_create(&t, 0, run, &v);
  a.n = 1;                                   //EXPECT CONFINED_SHARED
  pthread_join(t, 0);
}
void published_directly(void) {
  struct List a = {0};
  struct View v = { &a };
  published = &v;
  a.n = 1;                                   //EXPECT CONFINED_SHARED
}
void published_as_a_copy(void) {
  struct List a = {0};
  struct View v = { &a };
  struct View w = v;
  published = &w;
  a.n = 1;                                   //EXPECT CONFINED_SHARED
}
void published_as_an_assigned_copy(void) {
  struct List a = {0};
  struct View v = { &a }, w;
  w = v;
  published = &w;
  a.n = 1;                                   //EXPECT CONFINED_SHARED
}
