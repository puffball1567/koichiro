// Package clang calls libclang, which is loaded when it is first needed: building the package needs
// neither the library nor its headers. The functions keep the names libclang gives them, and the
// text a function returns is a Go string that needs no releasing.
package clang

/*
#cgo linux LDFLAGS: -ldl
#define _GNU_SOURCE
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#ifdef _WIN32
#include <windows.h>
static void *open_library(const char *path) { return (void *)LoadLibraryA(path); }
static void *symbol(void *lib, const char *name) { return (void *)GetProcAddress((HMODULE)lib, name); }
static char *library_file(void *lib, void *in) {
	char *buf = malloc(32768);
	DWORD n = GetModuleFileNameA((HMODULE)lib, buf, 32768);
	(void)in;
	if (n == 0 || n >= 32768) { free(buf); return NULL; }
	return buf;
}
#else
#include <dlfcn.h>
static void *open_library(const char *path) { return dlopen(path, RTLD_NOW); }
static void *symbol(void *lib, const char *name) { return dlsym(lib, name); }
static char *library_file(void *lib, void *in) {
	Dl_info info;
	(void)lib;
	if (in == NULL || dladdr(in, &info) == 0 || info.dli_fname == NULL) return NULL;
	return strdup(info.dli_fname);
}
#endif

typedef struct { const void *data; unsigned private_flags; } CXString;
// libclang keeps numbers in some of its pointers, which Go must not take for pointers.
typedef struct { int kind; int xdata; uintptr_t data[3]; } CXCursor;
typedef struct { uintptr_t ptr_data[2]; unsigned int_data; } CXSourceLocation;
typedef struct { uintptr_t ptr_data[2]; unsigned begin_int_data, end_int_data; } CXSourceRange;
typedef struct { unsigned int_data[4]; uintptr_t ptr_data; } CXToken;
typedef struct { int kind; uintptr_t data[2]; } CXType;
typedef struct { const char *filename; const char *contents; unsigned long length; } CXUnsavedFile;

static void * (*p_clang_createIndex)(int, int);
static void * w_clang_createIndex(int excludeDeclarationsFromPCH, int displayDiagnostics) { return p_clang_createIndex(excludeDeclarationsFromPCH, displayDiagnostics); }
static void (*p_clang_disposeIndex)(void *);
static void w_clang_disposeIndex(void * index) { p_clang_disposeIndex(index); }
static void * (*p_clang_parseTranslationUnit)(void *, const char *, const char *const *, int, void *, unsigned, unsigned);
static void (*p_clang_disposeTranslationUnit)(void *);
static void w_clang_disposeTranslationUnit(void * tu) { p_clang_disposeTranslationUnit(tu); }
static void * (*p_clang_getTranslationUnitTargetInfo)(void *);
static void * w_clang_getTranslationUnitTargetInfo(void * tu) { return p_clang_getTranslationUnitTargetInfo(tu); }
static void (*p_clang_TargetInfo_dispose)(void *);
static void w_clang_TargetInfo_dispose(void * info) { p_clang_TargetInfo_dispose(info); }
static CXString (*p_clang_TargetInfo_getTriple)(void *);
static CXString w_clang_TargetInfo_getTriple(void * info) { return p_clang_TargetInfo_getTriple(info); }
static int (*p_clang_TargetInfo_getPointerWidth)(void *);
static int w_clang_TargetInfo_getPointerWidth(void * info) { return p_clang_TargetInfo_getPointerWidth(info); }
static CXCursor (*p_clang_getTranslationUnitCursor)(void *);
static CXCursor w_clang_getTranslationUnitCursor(void * tu) { return p_clang_getTranslationUnitCursor(tu); }
static unsigned (*p_clang_getNumDiagnostics)(void *);
static unsigned w_clang_getNumDiagnostics(void * tu) { return p_clang_getNumDiagnostics(tu); }
static void * (*p_clang_getDiagnostic)(void *, unsigned);
static void * w_clang_getDiagnostic(void * tu, unsigned index) { return p_clang_getDiagnostic(tu, index); }
static int (*p_clang_getDiagnosticSeverity)(void *);
static int w_clang_getDiagnosticSeverity(void * diag) { return p_clang_getDiagnosticSeverity(diag); }
static CXString (*p_clang_getDiagnosticSpelling)(void *);
static CXString w_clang_getDiagnosticSpelling(void * diag) { return p_clang_getDiagnosticSpelling(diag); }
static void (*p_clang_disposeDiagnostic)(void *);
static void w_clang_disposeDiagnostic(void * diag) { p_clang_disposeDiagnostic(diag); }
static CXCursor (*p_clang_Cursor_getVarDeclInitializer)(CXCursor);
static CXCursor w_clang_Cursor_getVarDeclInitializer(CXCursor c) { return p_clang_Cursor_getVarDeclInitializer(c); }
static int (*p_clang_getCursorKind)(CXCursor);
static int w_clang_getCursorKind(CXCursor c) { return p_clang_getCursorKind(c); }
static int (*p_clang_getCursorLinkage)(CXCursor);
static int w_clang_getCursorLinkage(CXCursor c) { return p_clang_getCursorLinkage(c); }
static CXType (*p_clang_getCursorResultType)(CXCursor);
static CXType w_clang_getCursorResultType(CXCursor c) { return p_clang_getCursorResultType(c); }
static CXString (*p_clang_getClangVersion)(void);
static CXString w_clang_getClangVersion(void) { return p_clang_getClangVersion(); }
static CXString (*p_clang_getCursorSpelling)(CXCursor);
static CXString w_clang_getCursorSpelling(CXCursor c) { return p_clang_getCursorSpelling(c); }
static CXType (*p_clang_getCursorType)(CXCursor);
static CXType w_clang_getCursorType(CXCursor c) { return p_clang_getCursorType(c); }
static CXType (*p_clang_getResultType)(CXType);
static CXType w_clang_getResultType(CXType t) { return p_clang_getResultType(t); }
static CXType (*p_clang_getCanonicalType)(CXType);
static CXType w_clang_getCanonicalType(CXType t) { return p_clang_getCanonicalType(t); }
static unsigned (*p_clang_equalTypes)(CXType, CXType);
static unsigned w_clang_equalTypes(CXType a, CXType b) { return p_clang_equalTypes(a, b); }
static CXCursor (*p_clang_getCursorSemanticParent)(CXCursor);
static CXCursor w_clang_getCursorSemanticParent(CXCursor c) { return p_clang_getCursorSemanticParent(c); }
static int (*p_clang_getCursorExceptionSpecificationType)(CXCursor);
static int w_clang_getCursorExceptionSpecificationType(CXCursor c) { return p_clang_getCursorExceptionSpecificationType(c); }
static CXString (*p_clang_getTypeSpelling)(CXType);
static CXString w_clang_getTypeSpelling(CXType t) { return p_clang_getTypeSpelling(t); }
static unsigned (*p_clang_isConstQualifiedType)(CXType);
static unsigned w_clang_isConstQualifiedType(CXType t) { return p_clang_isConstQualifiedType(t); }
static unsigned (*p_clang_isVolatileQualifiedType)(CXType);
static unsigned w_clang_isVolatileQualifiedType(CXType t) { return p_clang_isVolatileQualifiedType(t); }
static unsigned (*p_clang_isExpression)(int);
static unsigned w_clang_isExpression(int k) { return p_clang_isExpression(k); }
static CXCursor (*p_clang_getTypeDeclaration)(CXType);
static CXCursor w_clang_getTypeDeclaration(CXType t) { return p_clang_getTypeDeclaration(t); }
static CXCursor (*p_clang_getCursorDefinition)(CXCursor);
static CXCursor w_clang_getCursorDefinition(CXCursor c) { return p_clang_getCursorDefinition(c); }
static CXCursor (*p_clang_getCanonicalCursor)(CXCursor);
static CXCursor w_clang_getCanonicalCursor(CXCursor c) { return p_clang_getCanonicalCursor(c); }
static unsigned (*p_clang_isCursorDefinition)(CXCursor);
static unsigned w_clang_isCursorDefinition(CXCursor c) { return p_clang_isCursorDefinition(c); }
static unsigned (*p_clang_CXXMethod_isVirtual)(CXCursor);
static unsigned w_clang_CXXMethod_isVirtual(CXCursor c) { return p_clang_CXXMethod_isVirtual(c); }
static unsigned (*p_clang_CXXMethod_isConst)(CXCursor);
static unsigned w_clang_CXXMethod_isConst(CXCursor c) { return p_clang_CXXMethod_isConst(c); }
static CXType (*p_clang_getPointeeType)(CXType);
static CXType w_clang_getPointeeType(CXType t) { return p_clang_getPointeeType(t); }
static unsigned (*p_clang_isPODType)(CXType);
static unsigned w_clang_isPODType(CXType t) { return p_clang_isPODType(t); }
static CXType (*p_clang_getArrayElementType)(CXType);
static CXType w_clang_getArrayElementType(CXType t) { return p_clang_getArrayElementType(t); }
static long long (*p_clang_Type_getAlignOf)(CXType);
static long long w_clang_Type_getAlignOf(CXType t) { return p_clang_Type_getAlignOf(t); }
static int (*p_clang_Type_getNumTemplateArguments)(CXType);
static int w_clang_Type_getNumTemplateArguments(CXType t) { return p_clang_Type_getNumTemplateArguments(t); }
static CXType (*p_clang_Type_getTemplateArgumentAsType)(CXType, unsigned);
static CXType w_clang_Type_getTemplateArgumentAsType(CXType t, unsigned i) { return p_clang_Type_getTemplateArgumentAsType(t, i); }
static CXCursor (*p_clang_getSpecializedCursorTemplate)(CXCursor);
static CXCursor w_clang_getSpecializedCursorTemplate(CXCursor c) { return p_clang_getSpecializedCursorTemplate(c); }
static long long (*p_clang_Type_getSizeOf)(CXType);
static long long w_clang_Type_getSizeOf(CXType t) { return p_clang_Type_getSizeOf(t); }
static long long (*p_clang_getArraySize)(CXType);
static long long w_clang_getArraySize(CXType t) { return p_clang_getArraySize(t); }
static int (*p_clang_Cursor_getStorageClass)(CXCursor);
static int w_clang_Cursor_getStorageClass(CXCursor c) { return p_clang_Cursor_getStorageClass(c); }
static CXString (*p_clang_getCursorUSR)(CXCursor);
static CXString w_clang_getCursorUSR(CXCursor c) { return p_clang_getCursorUSR(c); }
static CXString (*p_clang_Cursor_getMangling)(CXCursor);
static CXString w_clang_Cursor_getMangling(CXCursor c) { return p_clang_Cursor_getMangling(c); }
static CXSourceRange (*p_clang_getCursorExtent)(CXCursor);
static CXSourceRange w_clang_getCursorExtent(CXCursor c) { return p_clang_getCursorExtent(c); }
static CXSourceLocation (*p_clang_getCursorLocation)(CXCursor);
static CXSourceLocation w_clang_getCursorLocation(CXCursor c) { return p_clang_getCursorLocation(c); }
static unsigned (*p_clang_CXXConstructor_isCopyConstructor)(CXCursor);
static unsigned w_clang_CXXConstructor_isCopyConstructor(CXCursor c) { return p_clang_CXXConstructor_isCopyConstructor(c); }
static unsigned (*p_clang_CXXMethod_isDefaulted)(CXCursor);
static unsigned w_clang_CXXMethod_isDefaulted(CXCursor c) { return p_clang_CXXMethod_isDefaulted(c); }
static int (*p_clang_Cursor_isNull)(CXCursor);
static int w_clang_Cursor_isNull(CXCursor c) { return p_clang_Cursor_isNull(c); }
static CXCursor (*p_clang_getNullCursor)(void);
static CXCursor w_clang_getNullCursor(void) { return p_clang_getNullCursor(); }
static int (*p_clang_getCursorLanguage)(CXCursor);
static int w_clang_getCursorLanguage(CXCursor c) { return p_clang_getCursorLanguage(c); }
static unsigned (*p_clang_equalCursors)(CXCursor, CXCursor);
static unsigned w_clang_equalCursors(CXCursor a, CXCursor b) { return p_clang_equalCursors(a, b); }
static int (*p_clang_Location_isFromMainFile)(CXSourceLocation);
static int w_clang_Location_isFromMainFile(CXSourceLocation loc) { return p_clang_Location_isFromMainFile(loc); }
static CXSourceLocation (*p_clang_getRangeStart)(CXSourceRange);
static CXSourceLocation w_clang_getRangeStart(CXSourceRange r) { return p_clang_getRangeStart(r); }
static CXSourceLocation (*p_clang_getRangeEnd)(CXSourceRange);
static CXSourceLocation w_clang_getRangeEnd(CXSourceRange r) { return p_clang_getRangeEnd(r); }
static unsigned (*p_clang_equalLocations)(CXSourceLocation, CXSourceLocation);
static unsigned w_clang_equalLocations(CXSourceLocation a, CXSourceLocation b) { return p_clang_equalLocations(a, b); }
static void (*p_clang_getExpansionLocation)(CXSourceLocation, void **, unsigned *, unsigned *, unsigned *);
static void (*p_clang_getFileLocation)(CXSourceLocation, void **, unsigned *, unsigned *, unsigned *);
static void (*p_clang_tokenize)(void *, CXSourceRange, CXToken **, unsigned *);
static int (*p_clang_getTokenKind)(CXToken);
static int w_clang_getTokenKind(CXToken t) { return p_clang_getTokenKind(t); }
static CXString (*p_clang_getTokenSpelling)(void *, CXToken);
static CXString w_clang_getTokenSpelling(void * tu, CXToken t) { return p_clang_getTokenSpelling(tu, t); }
static CXSourceLocation (*p_clang_getTokenLocation)(void *, CXToken);
static CXSourceLocation w_clang_getTokenLocation(void * tu, CXToken t) { return p_clang_getTokenLocation(tu, t); }
static CXSourceRange (*p_clang_getTokenExtent)(void *, CXToken);
static CXSourceRange w_clang_getTokenExtent(void * tu, CXToken t) { return p_clang_getTokenExtent(tu, t); }
static void (*p_clang_disposeTokens)(void *, CXToken *, unsigned);
static CXString (*p_clang_getFileName)(void *);
static CXString w_clang_getFileName(void * file) { return p_clang_getFileName(file); }
static void * (*p_clang_getFile)(void *, const char *);
static const char * (*p_clang_getFileContents)(void *, void *, size_t *);
static CXSourceLocation (*p_clang_getLocationForOffset)(void *, void *, unsigned);
static CXSourceLocation w_clang_getLocationForOffset(void * tu, void * file, unsigned offset) { return p_clang_getLocationForOffset(tu, file, offset); }
static CXSourceRange (*p_clang_getRange)(CXSourceLocation, CXSourceLocation);
static CXSourceRange w_clang_getRange(CXSourceLocation rangeBegin, CXSourceLocation rangeEnd) { return p_clang_getRange(rangeBegin, rangeEnd); }
static int (*p_clang_Location_isInSystemHeader)(CXSourceLocation);
static int w_clang_Location_isInSystemHeader(CXSourceLocation loc) { return p_clang_Location_isInSystemHeader(loc); }
static const char * (*p_clang_getCString)(CXString);
static void (*p_clang_disposeString)(CXString);
static void * (*p_clang_Cursor_Evaluate)(CXCursor);
static void * w_clang_Cursor_Evaluate(CXCursor c) { return p_clang_Cursor_Evaluate(c); }
static int (*p_clang_EvalResult_getKind)(void *);
static int w_clang_EvalResult_getKind(void * e) { return p_clang_EvalResult_getKind(e); }
static long long (*p_clang_EvalResult_getAsLongLong)(void *);
static long long w_clang_EvalResult_getAsLongLong(void * e) { return p_clang_EvalResult_getAsLongLong(e); }
static unsigned (*p_clang_EvalResult_isUnsignedInt)(void *);
static unsigned w_clang_EvalResult_isUnsignedInt(void * e) { return p_clang_EvalResult_isUnsignedInt(e); }
static unsigned long long (*p_clang_EvalResult_getAsUnsigned)(void *);
static unsigned long long w_clang_EvalResult_getAsUnsigned(void * e) { return p_clang_EvalResult_getAsUnsigned(e); }
static void (*p_clang_EvalResult_dispose)(void *);
static void w_clang_EvalResult_dispose(void * e) { p_clang_EvalResult_dispose(e); }
static long long (*p_clang_Cursor_getOffsetOfField)(CXCursor);
static long long w_clang_Cursor_getOffsetOfField(CXCursor c) { return p_clang_Cursor_getOffsetOfField(c); }
static unsigned (*p_clang_Cursor_isBitField)(CXCursor);
static unsigned w_clang_Cursor_isBitField(CXCursor c) { return p_clang_Cursor_isBitField(c); }
static unsigned (*p_clang_Type_visitFields)(CXType, int (*)(CXCursor, void *), void *);
static unsigned (*p_clang_visitChildren)(CXCursor, int (*)(CXCursor, CXCursor, void *), void *);
static void (*p_clang_getInclusions)(void *, void (*)(void *, CXSourceLocation *, unsigned, void *), void *);
static CXCursor (*p_clang_getCursorReferenced)(CXCursor);
static CXCursor w_clang_getCursorReferenced(CXCursor c) { return p_clang_getCursorReferenced(c); }
static int (*p_clang_Cursor_getNumArguments)(CXCursor);
static int w_clang_Cursor_getNumArguments(CXCursor c) { return p_clang_Cursor_getNumArguments(c); }
static CXCursor (*p_clang_Cursor_getArgument)(CXCursor, unsigned);
static CXCursor w_clang_Cursor_getArgument(CXCursor c, unsigned index) { return p_clang_Cursor_getArgument(c, index); }

static const struct { const char *name; void **at; } functions[] = {
	{"clang_createIndex", (void **)&p_clang_createIndex},
	{"clang_disposeIndex", (void **)&p_clang_disposeIndex},
	{"clang_parseTranslationUnit", (void **)&p_clang_parseTranslationUnit},
	{"clang_disposeTranslationUnit", (void **)&p_clang_disposeTranslationUnit},
	{"clang_getTranslationUnitTargetInfo", (void **)&p_clang_getTranslationUnitTargetInfo},
	{"clang_TargetInfo_dispose", (void **)&p_clang_TargetInfo_dispose},
	{"clang_TargetInfo_getTriple", (void **)&p_clang_TargetInfo_getTriple},
	{"clang_TargetInfo_getPointerWidth", (void **)&p_clang_TargetInfo_getPointerWidth},
	{"clang_getTranslationUnitCursor", (void **)&p_clang_getTranslationUnitCursor},
	{"clang_getNumDiagnostics", (void **)&p_clang_getNumDiagnostics},
	{"clang_getDiagnostic", (void **)&p_clang_getDiagnostic},
	{"clang_getDiagnosticSeverity", (void **)&p_clang_getDiagnosticSeverity},
	{"clang_getDiagnosticSpelling", (void **)&p_clang_getDiagnosticSpelling},
	{"clang_disposeDiagnostic", (void **)&p_clang_disposeDiagnostic},
	{"clang_Cursor_getVarDeclInitializer", (void **)&p_clang_Cursor_getVarDeclInitializer},
	{"clang_getCursorKind", (void **)&p_clang_getCursorKind},
	{"clang_getCursorLinkage", (void **)&p_clang_getCursorLinkage},
	{"clang_getCursorResultType", (void **)&p_clang_getCursorResultType},
	{"clang_getClangVersion", (void **)&p_clang_getClangVersion},
	{"clang_getCursorSpelling", (void **)&p_clang_getCursorSpelling},
	{"clang_getCursorType", (void **)&p_clang_getCursorType},
	{"clang_getResultType", (void **)&p_clang_getResultType},
	{"clang_getCanonicalType", (void **)&p_clang_getCanonicalType},
	{"clang_equalTypes", (void **)&p_clang_equalTypes},
	{"clang_getCursorSemanticParent", (void **)&p_clang_getCursorSemanticParent},
	{"clang_getCursorExceptionSpecificationType", (void **)&p_clang_getCursorExceptionSpecificationType},
	{"clang_getTypeSpelling", (void **)&p_clang_getTypeSpelling},
	{"clang_isConstQualifiedType", (void **)&p_clang_isConstQualifiedType},
	{"clang_isVolatileQualifiedType", (void **)&p_clang_isVolatileQualifiedType},
	{"clang_isExpression", (void **)&p_clang_isExpression},
	{"clang_getTypeDeclaration", (void **)&p_clang_getTypeDeclaration},
	{"clang_getCursorDefinition", (void **)&p_clang_getCursorDefinition},
	{"clang_getCanonicalCursor", (void **)&p_clang_getCanonicalCursor},
	{"clang_isCursorDefinition", (void **)&p_clang_isCursorDefinition},
	{"clang_CXXMethod_isVirtual", (void **)&p_clang_CXXMethod_isVirtual},
	{"clang_CXXMethod_isConst", (void **)&p_clang_CXXMethod_isConst},
	{"clang_getPointeeType", (void **)&p_clang_getPointeeType},
	{"clang_isPODType", (void **)&p_clang_isPODType},
	{"clang_getArrayElementType", (void **)&p_clang_getArrayElementType},
	{"clang_Type_getAlignOf", (void **)&p_clang_Type_getAlignOf},
	{"clang_Type_getNumTemplateArguments", (void **)&p_clang_Type_getNumTemplateArguments},
	{"clang_Type_getTemplateArgumentAsType", (void **)&p_clang_Type_getTemplateArgumentAsType},
	{"clang_getSpecializedCursorTemplate", (void **)&p_clang_getSpecializedCursorTemplate},
	{"clang_Type_getSizeOf", (void **)&p_clang_Type_getSizeOf},
	{"clang_getArraySize", (void **)&p_clang_getArraySize},
	{"clang_Cursor_getStorageClass", (void **)&p_clang_Cursor_getStorageClass},
	{"clang_getCursorUSR", (void **)&p_clang_getCursorUSR},
	{"clang_Cursor_getMangling", (void **)&p_clang_Cursor_getMangling},
	{"clang_getCursorExtent", (void **)&p_clang_getCursorExtent},
	{"clang_getCursorLocation", (void **)&p_clang_getCursorLocation},
	{"clang_CXXConstructor_isCopyConstructor", (void **)&p_clang_CXXConstructor_isCopyConstructor},
	{"clang_CXXMethod_isDefaulted", (void **)&p_clang_CXXMethod_isDefaulted},
	{"clang_Cursor_isNull", (void **)&p_clang_Cursor_isNull},
	{"clang_getNullCursor", (void **)&p_clang_getNullCursor},
	{"clang_getCursorLanguage", (void **)&p_clang_getCursorLanguage},
	{"clang_equalCursors", (void **)&p_clang_equalCursors},
	{"clang_Location_isFromMainFile", (void **)&p_clang_Location_isFromMainFile},
	{"clang_getRangeStart", (void **)&p_clang_getRangeStart},
	{"clang_getRangeEnd", (void **)&p_clang_getRangeEnd},
	{"clang_equalLocations", (void **)&p_clang_equalLocations},
	{"clang_getExpansionLocation", (void **)&p_clang_getExpansionLocation},
	{"clang_getFileLocation", (void **)&p_clang_getFileLocation},
	{"clang_tokenize", (void **)&p_clang_tokenize},
	{"clang_getTokenKind", (void **)&p_clang_getTokenKind},
	{"clang_getTokenSpelling", (void **)&p_clang_getTokenSpelling},
	{"clang_getTokenLocation", (void **)&p_clang_getTokenLocation},
	{"clang_getTokenExtent", (void **)&p_clang_getTokenExtent},
	{"clang_disposeTokens", (void **)&p_clang_disposeTokens},
	{"clang_getFileName", (void **)&p_clang_getFileName},
	{"clang_getFile", (void **)&p_clang_getFile},
	{"clang_getFileContents", (void **)&p_clang_getFileContents},
	{"clang_getLocationForOffset", (void **)&p_clang_getLocationForOffset},
	{"clang_getRange", (void **)&p_clang_getRange},
	{"clang_Location_isInSystemHeader", (void **)&p_clang_Location_isInSystemHeader},
	{"clang_getCString", (void **)&p_clang_getCString},
	{"clang_disposeString", (void **)&p_clang_disposeString},
	{"clang_Cursor_Evaluate", (void **)&p_clang_Cursor_Evaluate},
	{"clang_EvalResult_getKind", (void **)&p_clang_EvalResult_getKind},
	{"clang_EvalResult_getAsLongLong", (void **)&p_clang_EvalResult_getAsLongLong},
	{"clang_EvalResult_isUnsignedInt", (void **)&p_clang_EvalResult_isUnsignedInt},
	{"clang_EvalResult_getAsUnsigned", (void **)&p_clang_EvalResult_getAsUnsigned},
	{"clang_EvalResult_dispose", (void **)&p_clang_EvalResult_dispose},
	{"clang_Cursor_getOffsetOfField", (void **)&p_clang_Cursor_getOffsetOfField},
	{"clang_Cursor_isBitField", (void **)&p_clang_Cursor_isBitField},
	{"clang_Type_visitFields", (void **)&p_clang_Type_visitFields},
	{"clang_visitChildren", (void **)&p_clang_visitChildren},
	{"clang_getInclusions", (void **)&p_clang_getInclusions},
	{"clang_getCursorReferenced", (void **)&p_clang_getCursorReferenced},
	{"clang_Cursor_getNumArguments", (void **)&p_clang_Cursor_getNumArguments},
	{"clang_Cursor_getArgument", (void **)&p_clang_Cursor_getArgument},
};

// load_functions returns the name of the first function the library does not have.
static const char *load_functions(void *lib) {
	for (size_t i = 0; i < sizeof functions / sizeof functions[0]; i++) {
		void *f = symbol(lib, functions[i].name);
		if (f == NULL) return functions[i].name;
		*functions[i].at = f;
	}
	return NULL;
}
static char *loaded_file(void *lib) { return library_file(lib, symbol(lib, "clang_createIndex")); }

static const char *w_text(CXString s) { return p_clang_getCString(s); }
static void w_drop(CXString s) { p_clang_disposeString(s); }

typedef struct { CXCursor *items; size_t n, cap; } cursor_list;
static void add_cursor(cursor_list *l, CXCursor c) {
	if (l->n == l->cap) {
		l->cap = l->cap ? l->cap * 2 : 8;
		l->items = realloc(l->items, l->cap * sizeof *l->items);
		if (l->items == NULL) abort();
	}
	l->items[l->n++] = c;
}
static int add_child(CXCursor c, CXCursor parent, void *to) { (void)parent; add_cursor(to, c); return 1; }
static int add_field(CXCursor c, void *to) { add_cursor(to, c); return 1; }
static cursor_list children(CXCursor c) {
	cursor_list l = {0};
	p_clang_visitChildren(c, add_child, &l);
	return l;
}
static cursor_list fields(CXType t) {
	cursor_list l = {0};
	p_clang_Type_visitFields(t, add_field, &l);
	return l;
}

typedef struct { void *file; CXSourceLocation *stack; unsigned depth; } inclusion;
typedef struct { inclusion *items; size_t n, cap; } inclusion_list;
static void add_inclusion(void *file, CXSourceLocation *stack, unsigned depth, void *to) {
	inclusion_list *l = to;
	if (l->n == l->cap) {
		l->cap = l->cap ? l->cap * 2 : 64;
		l->items = realloc(l->items, l->cap * sizeof *l->items);
		if (l->items == NULL) abort();
	}
	inclusion i = {file, malloc((depth ? depth : 1) * sizeof *stack), depth};
	if (i.stack == NULL) abort();
	memcpy(i.stack, stack, depth * sizeof *stack);
	l->items[l->n++] = i;
}
static inclusion_list inclusions(void *tu) {
	inclusion_list l = {0};
	p_clang_getInclusions(tu, add_inclusion, &l);
	return l;
}

static void *w_parse(void *index, const char *name, const char **args, int n, CXUnsavedFile *files,
	unsigned nfiles, unsigned options) {
	return p_clang_parseTranslationUnit(index, name, args, n, files, nfiles, options);
}
static const char *w_contents(void *tu, void *file, size_t *size) { return p_clang_getFileContents(tu, file, size); }
static void w_tokenize(void *tu, CXSourceRange r, CXToken **t, unsigned *n) { p_clang_tokenize(tu, r, t, n); }
static void w_dispose_tokens(void *tu, CXToken *t, unsigned n) { p_clang_disposeTokens(tu, t, n); }
static void *w_file(void *tu, const char *name) { return p_clang_getFile(tu, name); }
typedef struct { void *file; unsigned line, column, offset; } place;
static place w_expansion(CXSourceLocation l) {
	place p = {0};
	p_clang_getExpansionLocation(l, &p.file, &p.line, &p.column, &p.offset);
	return p;
}
static place w_file_location(CXSourceLocation l) {
	place p = {0};
	p_clang_getFileLocation(l, &p.file, &p.line, &p.column, &p.offset);
	return p;
}
*/
import "C"

import (
	"path/filepath"
	"unsafe"
)

type (
	CXIndex           unsafe.Pointer
	CXTranslationUnit unsafe.Pointer
	CXFile            unsafe.Pointer
	CXTargetInfo      unsafe.Pointer
	CXEvalResult      unsafe.Pointer
	CXString          = string

	CXCursor struct {
		Kind  int32
		xdata int32
		data  [3]uintptr
	}
	CXSourceLocation struct {
		ptrData [2]uintptr
		intData uint32
	}
	CXSourceRange struct {
		ptrData            [2]uintptr
		beginData, endData uint32
	}
	CXToken struct {
		intData [4]uint32
		ptrData uintptr
	}
	CXType struct {
		Kind int32
		data [2]uintptr
	}
	// CXUnsavedFile is the text to read in place of a file.
	CXUnsavedFile struct{ Filename, Contents string }
	// CXChildVisitResult says how a visit goes on.
	CXChildVisitResult int32
)

const (
	CvrBreak CXChildVisitResult = iota
	CvrContinue
	CvrRecurse
)

const CXEval_Int = 1

const (
	CkFieldDecl           = 6
	CkEnumConstantDecl    = 7
	CkFunctionDecl        = 8
	CkUnexposedDecl       = 1
	CkStructDecl          = 2
	CkUnionDecl           = 3
	CkClassDecl           = 4
	CkCXXMethod           = 21
	CkNamespace           = 22
	CkLinkageSpec         = 23
	CkConstructor         = 24
	CkDestructor          = 25
	CkConversionFunction  = 26
	CkFunctionTemplate    = 30
	CkClassTemplate       = 31
	CkVarDecl             = 9
	CkParmDecl            = 10
	CkCXXBaseSpecifier    = 44
	CkTypeRef             = 43
	CkMemberRef           = 47
	CkCallExpr            = 103
	CkDeclRefExpr         = 101
	CkMemberRefExpr       = 102
	CkBinaryOperator      = 114
	CkCompoundAssign      = 115
	CkUnaryOperator       = 112
	CkIfStmt              = 205
	CkSwitchStmt          = 206
	CkCaseStmt            = 203
	CkDefaultStmt         = 204
	CkWhileStmt           = 207
	CkDoStmt              = 208
	CkForStmt             = 209
	CkCompoundStmt        = 202
	CkLabelStmt           = 201
	CkGotoStmt            = 210
	CkIndirectGotoStmt    = 211
	CkContinueStmt        = 212
	CkBreakStmt           = 213
	CkReturnStmt          = 214
	CkDeclStmt            = 231
	CkParenExpr           = 111
	CkUnexposedExpr       = 100
	CkIntegerLiteral      = 106
	CkStringLiteral       = 109
	CkArraySubscriptExpr  = 113
	CkCStyleCastExpr      = 117
	CkCXXNewExpr          = 134
	CkCXXThisExpr         = 132
	CkCXXThrowExpr        = 133
	CkCXXCatchStmt        = 223
	CkCXXTryStmt          = 224
	CkConditionalOperator = 116
	CkSizeOfExpr          = 136
	CkCompoundLiteralExpr = 118
	CkInitListExpr        = 119
	CkStmtExpr            = 121
	CkGenericSelection    = 122
	CkLambdaExpr          = 144
	CkCXXForRangeStmt     = 225
	CkCXXDeleteExpr       = 135
	TyRecord              = 105
	TyEnum                = 106
	TyPointer             = 101
	TyLValueReference     = 103
	TyRValueReference     = 104
	TyConstantArray       = 112
	TyIncompleteArray     = 114
	TyVariableArray       = 115
	TyDependentSizedArray = 116
	ScStatic              = 3
	ScExtern              = 2
	TkPunctuation         = 0
	TkKeyword             = 1
	TkIdentifier          = 2
	TkLiteral             = 3
	TkComment             = 4
)

func text(s C.CXString) string {
	t := C.GoString(C.w_text(s))
	C.w_drop(s)
	return t
}

func cursors(l C.cursor_list) []CXCursor {
	if l.n == 0 {
		return nil
	}
	out := make([]CXCursor, int(l.n))
	copy(out, unsafe.Slice((*CXCursor)(unsafe.Pointer(l.items)), int(l.n)))
	C.free(unsafe.Pointer(l.items))
	return out
}

func rawChildren(c CXCursor) []CXCursor {
	return cursors(C.children(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

// Clang_visitChildren calls visit for the children of parent, and below those it answers CvrRecurse
// for. The result is not 0 where a call answered CvrBreak.
func Clang_visitChildren(parent CXCursor, visit func(c, parent CXCursor) CXChildVisitResult) uint32 {
	for _, c := range rawChildren(parent) {
		switch visit(c, parent) {
		case CvrBreak:
			return 1
		case CvrRecurse:
			if Clang_visitChildren(c, visit) != 0 {
				return 1
			}
		}
	}
	return 0
}

// Clang_Type_visitFields calls visit for the fields of a record until it answers 0.
func Clang_Type_visitFields(t CXType, visit func(c CXCursor) int32) uint32 {
	for _, c := range cursors(C.fields(*(*C.CXType)(unsafe.Pointer(&t)))) {
		if visit(c) == 0 {
			return 1
		}
	}
	return 0
}

// Clang_getInclusions calls visit for every file read, with the places it was included from.
func Clang_getInclusions(tu CXTranslationUnit, visit func(included CXFile, stack []CXSourceLocation)) {
	l := C.inclusions(unsafe.Pointer(tu))
	for _, i := range unsafe.Slice(l.items, int(l.n)) {
		stack := make([]CXSourceLocation, int(i.depth))
		copy(stack, unsafe.Slice((*CXSourceLocation)(unsafe.Pointer(i.stack)), int(i.depth)))
		C.free(unsafe.Pointer(i.stack))
		visit(CXFile(i.file), stack)
	}
	C.free(unsafe.Pointer(l.items))
}

// Clang_getFileContents returns the text of a file as it was read; size, if given, is set to its
// length.
func Clang_getFileContents(tu CXTranslationUnit, file CXFile, size *uint64) string {
	var n C.size_t
	p := C.w_contents(unsafe.Pointer(tu), unsafe.Pointer(file), &n)
	if size != nil {
		*size = uint64(n)
	}
	if p == nil {
		return ""
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(p)), int(n)))
}

func Clang_parseTranslationUnit(index CXIndex, name string, args []string, unsaved []CXUnsavedFile, options uint32) CXTranslationUnit {
	var held []unsafe.Pointer
	keep := func(p unsafe.Pointer) unsafe.Pointer {
		held = append(held, p)
		return p
	}
	defer func() {
		for _, p := range held {
			C.free(p)
		}
	}()
	argv := unsafe.Slice((**C.char)(keep(C.malloc(C.size_t(len(args)+1)*C.size_t(unsafe.Sizeof(uintptr(0)))))), len(args)+1)
	for i, a := range args {
		argv[i] = (*C.char)(keep(unsafe.Pointer(C.CString(a))))
	}
	argv[len(args)] = nil
	files := unsafe.Slice((*C.CXUnsavedFile)(keep(C.malloc(C.size_t(len(unsaved)+1)*C.size_t(unsafe.Sizeof(C.CXUnsavedFile{}))))), len(unsaved)+1)
	for i, f := range unsaved {
		files[i].filename = (*C.char)(keep(unsafe.Pointer(C.CString(f.Filename))))
		files[i].contents = (*C.char)(keep(unsafe.Pointer(C.CString(f.Contents))))
		files[i].length = C.ulong(len(f.Contents))
	}
	return CXTranslationUnit(C.w_parse(unsafe.Pointer(index), (*C.char)(keep(unsafe.Pointer(C.CString(name)))),
		&argv[0], C.int(len(args)), &files[0], C.uint(len(unsaved)), C.uint(options)))
}

func Clang_getFile(tu CXTranslationUnit, name string) CXFile {
	s := C.CString(name)
	defer C.free(unsafe.Pointer(s))
	return CXFile(C.w_file(unsafe.Pointer(tu), s))
}

// Clang_tokenize sets tokens to the tokens of a range, to be given to Clang_disposeTokens.
func Clang_tokenize(tu CXTranslationUnit, r CXSourceRange, tokens **CXToken, n *uint32) {
	var t *C.CXToken
	var k C.uint
	C.w_tokenize(unsafe.Pointer(tu), *(*C.CXSourceRange)(unsafe.Pointer(&r)), &t, &k)
	*tokens, *n = (*CXToken)(unsafe.Pointer(t)), uint32(k)
}

func Clang_disposeTokens(tu CXTranslationUnit, tokens *CXToken, n uint32) {
	C.w_dispose_tokens(unsafe.Pointer(tu), (*C.CXToken)(unsafe.Pointer(tokens)), C.uint(n))
}

func setPlace(p C.place, file *CXFile, line, column, offset *uint32) {
	if file != nil {
		*file = CXFile(p.file)
	}
	if line != nil {
		*line = uint32(p.line)
	}
	if column != nil {
		*column = uint32(p.column)
	}
	if offset != nil {
		*offset = uint32(p.offset)
	}
}

func Clang_getExpansionLocation(loc CXSourceLocation, file *CXFile, line, column, offset *uint32) {
	setPlace(C.w_expansion(*(*C.CXSourceLocation)(unsafe.Pointer(&loc))), file, line, column, offset)
}

func Clang_getFileLocation(loc CXSourceLocation, file *CXFile, line, column, offset *uint32) {
	setPlace(C.w_file_location(*(*C.CXSourceLocation)(unsafe.Pointer(&loc))), file, line, column, offset)
}

func Clang_createIndex(excludeDeclarationsFromPCH int32, displayDiagnostics int32) CXIndex {
	return CXIndex(C.w_clang_createIndex(C.int(excludeDeclarationsFromPCH), C.int(displayDiagnostics)))
}

func Clang_disposeIndex(index CXIndex) {
	C.w_clang_disposeIndex(unsafe.Pointer(index))
}

func Clang_disposeTranslationUnit(tu CXTranslationUnit) {
	C.w_clang_disposeTranslationUnit(unsafe.Pointer(tu))
}

func Clang_getTranslationUnitTargetInfo(tu CXTranslationUnit) CXTargetInfo {
	return CXTargetInfo(C.w_clang_getTranslationUnitTargetInfo(unsafe.Pointer(tu)))
}

func Clang_TargetInfo_dispose(info CXTargetInfo) {
	C.w_clang_TargetInfo_dispose(unsafe.Pointer(info))
}

func Clang_TargetInfo_getTriple(info CXTargetInfo) string {
	return text(C.w_clang_TargetInfo_getTriple(unsafe.Pointer(info)))
}

func Clang_TargetInfo_getPointerWidth(info CXTargetInfo) int32 {
	return int32(C.w_clang_TargetInfo_getPointerWidth(unsafe.Pointer(info)))
}

func Clang_getTranslationUnitCursor(tu CXTranslationUnit) CXCursor {
	out := C.w_clang_getTranslationUnitCursor(unsafe.Pointer(tu))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_getNumDiagnostics(tu CXTranslationUnit) uint32 {
	return uint32(C.w_clang_getNumDiagnostics(unsafe.Pointer(tu)))
}

func Clang_getDiagnostic(tu CXTranslationUnit, index uint32) unsafe.Pointer {
	return unsafe.Pointer(C.w_clang_getDiagnostic(unsafe.Pointer(tu), C.uint(index)))
}

func Clang_getDiagnosticSeverity(diag unsafe.Pointer) int32 {
	return int32(C.w_clang_getDiagnosticSeverity(unsafe.Pointer(diag)))
}

func Clang_getDiagnosticSpelling(diag unsafe.Pointer) string {
	return text(C.w_clang_getDiagnosticSpelling(unsafe.Pointer(diag)))
}

func Clang_disposeDiagnostic(diag unsafe.Pointer) {
	C.w_clang_disposeDiagnostic(unsafe.Pointer(diag))
}

func Clang_Cursor_getVarDeclInitializer(c CXCursor) CXCursor {
	out := C.w_clang_Cursor_getVarDeclInitializer(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_getCursorKind(c CXCursor) int32 {
	return int32(C.w_clang_getCursorKind(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getCursorLinkage(c CXCursor) int32 {
	return int32(C.w_clang_getCursorLinkage(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getCursorResultType(c CXCursor) CXType {
	out := C.w_clang_getCursorResultType(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXType)(unsafe.Pointer(&out))
}

func Clang_getClangVersion() string {
	return text(C.w_clang_getClangVersion())
}

func Clang_getCursorSpelling(c CXCursor) string {
	return text(C.w_clang_getCursorSpelling(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getCursorType(c CXCursor) CXType {
	out := C.w_clang_getCursorType(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXType)(unsafe.Pointer(&out))
}

func Clang_getResultType(t CXType) CXType {
	out := C.w_clang_getResultType(*(*C.CXType)(unsafe.Pointer(&t)))
	return *(*CXType)(unsafe.Pointer(&out))
}

func Clang_getCanonicalType(t CXType) CXType {
	out := C.w_clang_getCanonicalType(*(*C.CXType)(unsafe.Pointer(&t)))
	return *(*CXType)(unsafe.Pointer(&out))
}

func Clang_equalTypes(a CXType, b CXType) uint32 {
	return uint32(C.w_clang_equalTypes(*(*C.CXType)(unsafe.Pointer(&a)), *(*C.CXType)(unsafe.Pointer(&b))))
}

func Clang_getCursorSemanticParent(c CXCursor) CXCursor {
	out := C.w_clang_getCursorSemanticParent(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_getCursorExceptionSpecificationType(c CXCursor) int32 {
	return int32(C.w_clang_getCursorExceptionSpecificationType(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getTypeSpelling(t CXType) string {
	return text(C.w_clang_getTypeSpelling(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_isConstQualifiedType(t CXType) uint32 {
	return uint32(C.w_clang_isConstQualifiedType(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_isVolatileQualifiedType(t CXType) uint32 {
	return uint32(C.w_clang_isVolatileQualifiedType(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_isExpression(k int32) uint32 {
	return uint32(C.w_clang_isExpression(C.int(k)))
}

func Clang_getTypeDeclaration(t CXType) CXCursor {
	out := C.w_clang_getTypeDeclaration(*(*C.CXType)(unsafe.Pointer(&t)))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_getCursorDefinition(c CXCursor) CXCursor {
	out := C.w_clang_getCursorDefinition(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_getCanonicalCursor(c CXCursor) CXCursor {
	out := C.w_clang_getCanonicalCursor(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_isCursorDefinition(c CXCursor) uint32 {
	return uint32(C.w_clang_isCursorDefinition(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_CXXMethod_isVirtual(c CXCursor) uint32 {
	return uint32(C.w_clang_CXXMethod_isVirtual(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_CXXMethod_isConst(c CXCursor) uint32 {
	return uint32(C.w_clang_CXXMethod_isConst(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getPointeeType(t CXType) CXType {
	out := C.w_clang_getPointeeType(*(*C.CXType)(unsafe.Pointer(&t)))
	return *(*CXType)(unsafe.Pointer(&out))
}

func Clang_isPODType(t CXType) uint32 {
	return uint32(C.w_clang_isPODType(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_getArrayElementType(t CXType) CXType {
	out := C.w_clang_getArrayElementType(*(*C.CXType)(unsafe.Pointer(&t)))
	return *(*CXType)(unsafe.Pointer(&out))
}

func Clang_Type_getAlignOf(t CXType) int64 {
	return int64(C.w_clang_Type_getAlignOf(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_Type_getNumTemplateArguments(t CXType) int32 {
	return int32(C.w_clang_Type_getNumTemplateArguments(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_Type_getTemplateArgumentAsType(t CXType, i uint32) CXType {
	out := C.w_clang_Type_getTemplateArgumentAsType(*(*C.CXType)(unsafe.Pointer(&t)), C.uint(i))
	return *(*CXType)(unsafe.Pointer(&out))
}

func Clang_getSpecializedCursorTemplate(c CXCursor) CXCursor {
	out := C.w_clang_getSpecializedCursorTemplate(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_Type_getSizeOf(t CXType) int64 {
	return int64(C.w_clang_Type_getSizeOf(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_getArraySize(t CXType) int64 {
	return int64(C.w_clang_getArraySize(*(*C.CXType)(unsafe.Pointer(&t))))
}

func Clang_Cursor_getStorageClass(c CXCursor) int32 {
	return int32(C.w_clang_Cursor_getStorageClass(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getCursorUSR(c CXCursor) string {
	return text(C.w_clang_getCursorUSR(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_Cursor_getMangling(c CXCursor) string {
	return text(C.w_clang_Cursor_getMangling(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getCursorExtent(c CXCursor) CXSourceRange {
	out := C.w_clang_getCursorExtent(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXSourceRange)(unsafe.Pointer(&out))
}

func Clang_getCursorLocation(c CXCursor) CXSourceLocation {
	out := C.w_clang_getCursorLocation(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXSourceLocation)(unsafe.Pointer(&out))
}

func Clang_CXXConstructor_isCopyConstructor(c CXCursor) uint32 {
	return uint32(C.w_clang_CXXConstructor_isCopyConstructor(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_CXXMethod_isDefaulted(c CXCursor) uint32 {
	return uint32(C.w_clang_CXXMethod_isDefaulted(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_Cursor_isNull(c CXCursor) int32 {
	return int32(C.w_clang_Cursor_isNull(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_getNullCursor() CXCursor {
	out := C.w_clang_getNullCursor()
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func Clang_getCursorLanguage(c CXCursor) int32 {
	return int32(C.w_clang_getCursorLanguage(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_equalCursors(a CXCursor, b CXCursor) uint32 {
	return uint32(C.w_clang_equalCursors(*(*C.CXCursor)(unsafe.Pointer(&a)), *(*C.CXCursor)(unsafe.Pointer(&b))))
}

func Clang_Location_isFromMainFile(loc CXSourceLocation) int32 {
	return int32(C.w_clang_Location_isFromMainFile(*(*C.CXSourceLocation)(unsafe.Pointer(&loc))))
}

func Clang_getRangeStart(r CXSourceRange) CXSourceLocation {
	out := C.w_clang_getRangeStart(*(*C.CXSourceRange)(unsafe.Pointer(&r)))
	return *(*CXSourceLocation)(unsafe.Pointer(&out))
}

func Clang_getRangeEnd(r CXSourceRange) CXSourceLocation {
	out := C.w_clang_getRangeEnd(*(*C.CXSourceRange)(unsafe.Pointer(&r)))
	return *(*CXSourceLocation)(unsafe.Pointer(&out))
}

func Clang_equalLocations(a CXSourceLocation, b CXSourceLocation) uint32 {
	return uint32(C.w_clang_equalLocations(*(*C.CXSourceLocation)(unsafe.Pointer(&a)), *(*C.CXSourceLocation)(unsafe.Pointer(&b))))
}

func Clang_getTokenKind(t CXToken) int32 {
	return int32(C.w_clang_getTokenKind(*(*C.CXToken)(unsafe.Pointer(&t))))
}

func Clang_getTokenSpelling(tu CXTranslationUnit, t CXToken) string {
	return text(C.w_clang_getTokenSpelling(unsafe.Pointer(tu), *(*C.CXToken)(unsafe.Pointer(&t))))
}

func Clang_getTokenLocation(tu CXTranslationUnit, t CXToken) CXSourceLocation {
	out := C.w_clang_getTokenLocation(unsafe.Pointer(tu), *(*C.CXToken)(unsafe.Pointer(&t)))
	return *(*CXSourceLocation)(unsafe.Pointer(&out))
}

func Clang_getTokenExtent(tu CXTranslationUnit, t CXToken) CXSourceRange {
	out := C.w_clang_getTokenExtent(unsafe.Pointer(tu), *(*C.CXToken)(unsafe.Pointer(&t)))
	return *(*CXSourceRange)(unsafe.Pointer(&out))
}

func Clang_getFileName(file CXFile) string {
	return text(C.w_clang_getFileName(unsafe.Pointer(file)))
}

func Clang_getLocationForOffset(tu CXTranslationUnit, file CXFile, offset uint32) CXSourceLocation {
	out := C.w_clang_getLocationForOffset(unsafe.Pointer(tu), unsafe.Pointer(file), C.uint(offset))
	return *(*CXSourceLocation)(unsafe.Pointer(&out))
}

func Clang_getRange(rangeBegin CXSourceLocation, rangeEnd CXSourceLocation) CXSourceRange {
	out := C.w_clang_getRange(*(*C.CXSourceLocation)(unsafe.Pointer(&rangeBegin)), *(*C.CXSourceLocation)(unsafe.Pointer(&rangeEnd)))
	return *(*CXSourceRange)(unsafe.Pointer(&out))
}

func Clang_Location_isInSystemHeader(loc CXSourceLocation) int32 {
	return int32(C.w_clang_Location_isInSystemHeader(*(*C.CXSourceLocation)(unsafe.Pointer(&loc))))
}

func Clang_Cursor_Evaluate(c CXCursor) CXEvalResult {
	return CXEvalResult(C.w_clang_Cursor_Evaluate(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_EvalResult_getKind(e CXEvalResult) int32 {
	return int32(C.w_clang_EvalResult_getKind(unsafe.Pointer(e)))
}

func Clang_EvalResult_getAsLongLong(e CXEvalResult) int64 {
	return int64(C.w_clang_EvalResult_getAsLongLong(unsafe.Pointer(e)))
}

func Clang_EvalResult_isUnsignedInt(e CXEvalResult) uint32 {
	return uint32(C.w_clang_EvalResult_isUnsignedInt(unsafe.Pointer(e)))
}

func Clang_EvalResult_getAsUnsigned(e CXEvalResult) uint64 {
	return uint64(C.w_clang_EvalResult_getAsUnsigned(unsafe.Pointer(e)))
}

func Clang_EvalResult_dispose(e CXEvalResult) {
	C.w_clang_EvalResult_dispose(unsafe.Pointer(e))
}

func Clang_Cursor_getOffsetOfField(c CXCursor) int64 {
	return int64(C.w_clang_Cursor_getOffsetOfField(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func Clang_Cursor_isBitField(c CXCursor) uint32 {
	return uint32(C.w_clang_Cursor_isBitField(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func rawReferenced(c CXCursor) CXCursor {
	out := C.w_clang_getCursorReferenced(*(*C.CXCursor)(unsafe.Pointer(&c)))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

func rawNumArguments(c CXCursor) int32 {
	return int32(C.w_clang_Cursor_getNumArguments(*(*C.CXCursor)(unsafe.Pointer(&c))))
}

func rawArgument(c CXCursor, index uint32) CXCursor {
	out := C.w_clang_Cursor_getArgument(*(*C.CXCursor)(unsafe.Pointer(&c)), C.uint(index))
	return *(*CXCursor)(unsafe.Pointer(&out))
}

var library unsafe.Pointer

func loaded() bool { return library != nil }

// open loads the library at path. missing is a function it does not have.
func open(path string) (ok bool, missing string) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	lib := C.open_library(p)
	if lib == nil {
		return false, ""
	}
	if name := C.load_functions(lib); name != nil {
		return false, C.GoString(name)
	}
	library = lib
	return true, ""
}

// LibclangFile is the file libclang was loaded from; empty where that is not known.
func LibclangFile() string {
	if library == nil {
		return ""
	}
	p := C.loaded_file(library)
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	if file := C.GoString(p); filepath.IsAbs(file) {
		return file
	}
	return ""
}
