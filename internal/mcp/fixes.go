package mcp

// fixes says what resolves each finding of the configured checks.
var fixes = map[string]string{
	"FORBIDDEN_EFFECT": "The function, or something it calls, may perform an effect its profile forbids. The " +
		"call chain in the finding ends at the call that does. Remove that call from the checked " +
		"function's closure (do the work before entering the interrupt or no-heap region, or " +
		"pass in a buffer instead of allocating). Do not change the contract of the callee to " +
		"hide it: a contract is checked against the callee's body where that is among the " +
		"sources.",
	"MISSING_EFFECT_CONTRACT": "A function without a body in the analysed sources has no effect contract, so nothing is " +
		"known about what it does. Add its source to the project's `sources`, or declare it in a " +
		"contracts file: `{\"symbol\": \"c:@F@name\", \"effects\": [...], \"assumption\": \"id\"}` and " +
		"accept the assumption in the project file. For the C string functions and compiler " +
		"builtins, add the shipped `contracts/c-library.contracts.json`.",
	"UNSETTLED_EFFECT": "A C library function whose arguments decide what it does, called with arguments that " +
		"are not constants (a mode, flags, a stream or descriptor), or one that starts another " +
		"program. Write the constant at the call (`fopen(path, \"r\")`), or declare what the call " +
		"can do here in a contracts file with `\"effectVocabulary\": 2`.",
	"UNSTATED_EFFECT": "The contract for this function comes from a document that says nothing about `network`, " +
		"`process`, `file_write` and `output`. Check which of them each of its functions has, " +
		"list them in `effects`, and add `\"effectVocabulary\": 2` to the document.",
	"UNRESOLVED_EFFECT_CALL": "A call through a function pointer whose targets the source does not settle. The finding " +
		"names the pointer's symbol. If the pointer is a parameter, pass the function by name at " +
		"the call sites (koichiro follows what is passed). Otherwise declare an effect contract " +
		"for that symbol — a struct field (`c:@S@config@FI@read`) or a parameter " +
		"(`c:@F@walk@param:visit`): it covers every function the pointer may hold, and is " +
		"checked against every function the sources store in it.",
	"INCOMPLETE_EFFECT_CONTRACT": "koichiro knows this function allocates, but not whether it also blocks or waits. " +
		"Declare a contract for it that lists `heap_allocate` and whatever else it does.",
	"UNSUPPORTED_EFFECT_MODEL": "A construct whose effects koichiro does not model (inline assembly, a `sizeof` of a " +
		"variable length array, a cleanup attribute, C++ implicit calls). The obligation stays " +
		"unverified rather than passing. Move the construct out of the checked closure.",
	"CONTRACT_EFFECT_MISMATCH": "A contract says less than the code does: the function it describes — or a function " +
		"stored in the pointer it describes — may perform an effect the contract does not " +
		"declare. Fix the code, or correct the contract to what the function really does (the " +
		"profile is then checked against that).",
	"CONTRACT_BODY_UNVERIFIED": "A contract could not be checked against the function it covers, because that function's " +
		"own effects are not established. Resolve the findings inside that function first.",
	"CONTRACT_STORE_UNKNOWN": "Something that is not a named function is stored in a function pointer that has a " +
		"contract, so the contract cannot be checked against it. Store a function by name.",
	"UNACCEPTED_ASSUMPTION": "The result depends on a contract whose assumption the project file does not accept. Add " +
		"the assumption id to `acceptedAssumptions` only if a person has decided it holds.",
	"SAFETY_INPUT_ERROR": "The project or a contract file is not usable as written: an unknown key, a symbol that " +
		"matches nothing, a profile that does not exist, a source that does not parse. Nothing " +
		"was checked. Fix the file the message names.",
}
