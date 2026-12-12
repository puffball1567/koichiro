// @koichiro file
// A standard-library value that has been moved from is "valid but unspecified": reading it
// breaks no memory, but what it holds is not defined, so nothing can be expected of the read.
// Reading it before it is given a value again is USE_AFTER_MOVE. Only values some std::move
// in the function names are followed; a copy is not a move.
#include <algorithm>
#include <list>
#include <memory>
#include <string>
#include <utility>
#include <vector>

void sink(std::string s);
int show(const std::string &s);

int read_member() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  return (int)s1.size() + (int)s2.size();   //EXPECT USE_AFTER_MOVE
}

int passed_by_reference() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  return show(s1) + show(s2);   //EXPECT USE_AFTER_MOVE
}

std::string returned() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  sink(s2);
  return s1;   //EXPECT USE_AFTER_MOVE
}

int moved_into_call() {
  std::string s1 = "hello";
  sink(std::move(s1));
  return (int)s1.size();   //EXPECT USE_AFTER_MOVE
}

int copied_after_move() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  std::string s3 = s1;   //EXPECT USE_AFTER_MOVE
  return (int)s2.size() + (int)s3.size();
}

int left_operand() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  std::string s3 = s1 + "x";   //EXPECT USE_AFTER_MOVE
  return (int)s2.size() + (int)s3.size();
}

int compared() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  if (s1 == s2) return 1;   //EXPECT USE_AFTER_MOVE
  return 0;
}

int move_assigned() {
  std::string s1 = "hello";
  std::string s2;
  s2 = std::move(s1);
  return (int)s1.length() + (int)s2.size();   //EXPECT USE_AFTER_MOVE
}

int moved_on_one_path(bool c) {
  std::string s1 = "hello";
  std::string s2;
  if (c) s2 = std::move(s1);
  return (int)s1.size() + (int)s2.size();   //EXPECT USE_AFTER_MOVE
}

int moved_each_turn(std::vector<std::string> &all) {
  std::string s1 = "hello";
  for (int i = 0; i < 2; i++) {
    all.push_back(std::move(s1));   //EXPECT DOUBLE_MOVE
  }
  return 0;
}

int walked() {
  std::vector<int> v1 = {1, 2};
  std::vector<int> v2 = std::move(v1);
  int t = 0;
  for (int x : v1) t += x;   //EXPECT USE_AFTER_MOVE
  return t + (int)v2.size();
}

int address_taken() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  std::string *p = &s1;   //EXPECT USE_AFTER_MOVE
  return (int)p->size() + (int)s2.size();
}

int address_assigned() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  std::string *p = nullptr;
  p = &s1;   //EXPECT USE_AFTER_MOVE
  return (int)p->size() + (int)s2.size();
}

int through_reference() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  const std::string &r = s1;
  return (int)r.size() + (int)s2.size();   //EXPECT USE_AFTER_MOVE
}

int by_value_parameter(std::string s) {
  std::string t = std::move(s);
  return (int)s.size() + (int)t.size();   //EXPECT USE_AFTER_MOVE
}

void lvalue_reference_parameter(std::string &s) {
  sink(std::move(s));   //EXPECT BORROW_MOVED
}

// accepted

int rvalue_reference_parameter(std::string &&s) {
  std::string t = std::move(s);
  return (int)t.size();
}

int range_algorithm(std::list<std::string> &from, std::list<std::string> &to) {
  std::list<std::string>::iterator first = from.begin();
  std::list<std::string>::iterator out = to.begin();
  std::move(first, from.end(), out);   // the algorithm: `first` is an iterator, not moved from
  return first == from.end() ? 1 : 0;
}

int assigned_again() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  s1 = "again";
  return (int)s1.size() + (int)s2.size();
}

int cleared() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  s1.clear();
  return (int)s1.size() + (int)s2.size();
}

int refilled_each_turn(std::vector<std::string> &all) {
  std::string s1;
  for (int i = 0; i < 2; i++) {
    s1 = "again";
    all.push_back(std::move(s1));
  }
  return 0;
}

int moved_back() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  s1 = std::move(s2);
  return (int)s1.size();
}

int owner_moved_back() {
  std::unique_ptr<int> a = std::make_unique<int>(1);
  std::unique_ptr<int> b = std::move(a);
  a = std::move(b);
  return *a;
}

int not_read_again() {
  std::string s1 = "hello";
  std::string s2 = std::move(s1);
  return (int)s2.size();
}

int copy_is_not_a_move() {
  std::string s1 = "hello";
  std::string s2 = s1;
  return (int)s1.size() + (int)s2.size();
}
