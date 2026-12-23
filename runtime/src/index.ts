// @goesm/runtime: the semantic support library for TypeScript lowered from Go.
//
// Generated code imports this module as `$rt`. The runtime only implements Go
// semantics that JS does not have natively; it never decides Go typing
// questions, which goesm settles at compile time with go/types.

export * from "./types.ts";
export * from "./results.ts";
export * from "./iface.ts";
export * from "./panic.ts";
export * from "./slice.ts";
export * from "./map.ts";
export * from "./ptr.ts";
export * from "./string.ts";
export * from "./int.ts";
export * from "./pair.ts";
export * from "./chan.ts";
export * from "./interop.ts";
export * from "./complex.ts";
export * from "./host.ts";
export * from "./print.ts";
export * from "./unsafe.ts";
export { errText, fmtF, fmtFloatF, fmtNumberInt, fmtShortest, plainErr, quoteText } from "./fmt.ts";
export { jsonAbort, jsonDecode, jsonDecodeBytes, jsonFloat, jsonInt, jsonInt64, jsonKey, jsonMarshalString, jsonMarshalStringWith, jsonMarshalWith, jsonStr, jsonStrs, jsonUnmarshalString, jsonUnmarshalTo } from "./json.ts";

export * from "./http.ts";
