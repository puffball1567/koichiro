#include <cstdlib>
#include <memory>
#include <new>
// THE RAII PROMISE, WHEREVER THE MEMBER IS ALLOCATED. An `@raii` class's destructor has to release
// every member its instances allocate: in a constructor's body, in a constructor's member
// initializer list, or in a default member initializer. A class with no destructor of its own
// (none written, or `= default`) gets one from the compiler that releases nothing, so each instance
// leaks the member. A destructor whose class has a constructor defined in another file cannot be
// checked in this one: what that constructor allocates is not in view.

// no destructor at all
// @raii
class NoDtor {
public:
  NoDtor() {
    /* @mem t::nd { free: free, owner: data } */
    data = (char *)malloc(10);   //EXPECT LEAK
  }
private:
  char *data;
};

// a defaulted destructor is the compiler's: it releases nothing either
// @raii
class DefaultedDtor {
public:
  DefaultedDtor() {
    /* @mem t::dd { free: free, owner: data } */
    data = (char *)malloc(10);   //EXPECT LEAK
  }
  ~DefaultedDtor() = default;
private:
  char *data;
};

// allocated in the member initializer list, never released
// @raii
class InitList {
public:
  /* @mem t::il { free: free, owner: data } */
  InitList() : data((char *)malloc(10)) {}
  ~InitList() {}   //EXPECT LEAK
private:
  char *data;
};

// the same, released: nothing to report
// @raii
class InitListFreed {
public:
  /* @mem t::ilf { free: free, owner: data } */
  InitListFreed() : data((char *)malloc(10)) {}
  ~InitListFreed() { free(data); }
private:
  char *data;
};

// allocated by a default member initializer, released by nothing the class writes
// @raii
class MemberInit {
public:
  /* @mem t::mi { free: free, owner: data } */
  char *data = (char *)malloc(10);   //EXPECT LEAK
};

// allocated by a default member initializer, and a destructor that does not release it
// @raii
class MemberInitEmptyDtor {
public:
  /* @mem t::me { free: free, owner: data } */
  char *data = (char *)malloc(10);
  ~MemberInitEmptyDtor() {}   //EXPECT LEAK
};

// allocated by a default member initializer and released: nothing to report
// @raii
class MemberInitFreed {
public:
  /* @mem t::mf { free: free, owner: data } */
  char *data = (char *)malloc(10);
  ~MemberInitFreed() { free(data); }
};

// a smart pointer member releases what it is given: the generated destructor is enough
// @raii
class SmartMember {
public:
  SmartMember() : data(new char[10]) {}
  ~SmartMember() = default;
private:
  std::unique_ptr<char[]> data;
};

// a class template is checked as a class is
// @raii
template <typename T> class TemplateNoDtor {
public:
  /* @mem t::tn { free: delete, owner: data } */
  TemplateNoDtor() : data(new T()) {}   //EXPECT LEAK
private:
  T *data;
};

// the constructor is defined in another file: this destructor cannot be checked here
// @raii
class Split {
public:
  Split(int n);
  ~Split();
private:
  char *data;
};
Split::~Split() {}   //EXPECT RAII_CONSTRUCTOR_ELSEWHERE

static int use_all() {
  NoDtor a;
  DefaultedDtor b;
  InitList c;
  InitListFreed d;
  MemberInit e;
  MemberInitEmptyDtor f;
  MemberInitFreed g;
  return 0;
}
