"""Offline comparison of conditional creator orchestration with LangGraph."""

from collections.abc import Callable
from typing import TypedDict

from langgraph.graph import END, START, StateGraph


class State(TypedDict, total=False):
    request: str
    observations: list[dict]
    action: dict
    calls: int
    status: str
    result: str


def build_graph(
    decide: Callable[[str, list[dict]], dict],
    search_public: Callable[[str], list[dict]],
    max_calls: int = 2,
):
    """Keep tools and routing injectable so a fixture can run without an API key."""

    def choose(state: State):
        action = decide(state["request"], state.get("observations", []))
        name = action.get("tool")
        if name is None:
            result = action.get("answer")
            if not isinstance(result, str) or not result.strip():
                return {"status": "invalid_output"}
            return {"status": "completed", "result": result}
        if state.get("calls", 0) >= max_calls:
            return {"status": "budget"}
        query = action.get("query")
        if name != "search_public" or not isinstance(query, str) or not 0 < len(query.strip()) <= 160:
            return {"status": "invalid_tool"}
        return {"status": "tool", "action": {"query": query.strip()}}

    def execute(state: State):
        hits = search_public(state["action"]["query"])
        return {
            "observations": [*state.get("observations", []), {"references": hits}],
            "calls": state.get("calls", 0) + 1,
        }

    graph = StateGraph(State)
    graph.add_node("decide", choose)
    graph.add_node("search_public", execute)
    graph.add_edge(START, "decide")
    graph.add_conditional_edges("decide", lambda state: state["status"] == "tool", {True: "search_public", False: END})
    graph.add_edge("search_public", "decide")
    return graph.compile()
