// @koichiro file

// @raii
class Owner {
public:
  Owner() : p(new int(1)) {}
  ~Owner() { delete p; }
  int *p;
};

int use(bool b) {
  Owner o;
  int *q = new int[4];
  try {
    if (b) throw 1;
  } catch (int) {
    delete[] q;
    return 1;
  }
  delete[] q;
  return *o.p;
}
