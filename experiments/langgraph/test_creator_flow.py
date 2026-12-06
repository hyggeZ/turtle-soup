import unittest

from creator_flow import build_graph


class CreatorFlowTest(unittest.TestCase):
    def test_search_result_returns_to_model(self):
        def decide(_, observations):
            if observations:
                ref = observations[-1]["references"][0]
                return {"answer": f"可以参考 {ref['title']}"}
            return {"tool": "search_public", "query": "钟表"}

        graph = build_graph(decide, lambda query: [{"id": 1, "title": "钟表店"}] if query == "钟表" else [])
        end = graph.invoke({"request": "找一道钟表题"})
        self.assertEqual(end["status"], "completed")
        self.assertEqual(end["calls"], 1)
        self.assertEqual(end["result"], "可以参考 钟表店")

    def test_unregistered_tool_stops_before_execution(self):
        graph = build_graph(lambda *_: {"tool": "read_draft", "query": "其他人的草稿"}, self.fail)
        self.assertEqual(graph.invoke({"request": "请求私有草稿"})["status"], "invalid_tool")

    def test_cycle_stops_at_budget(self):
        graph = build_graph(lambda *_: {"tool": "search_public", "query": "钟表"}, lambda _: [])
        end = graph.invoke({"request": "持续搜索"})
        self.assertEqual((end["status"], end["calls"]), ("budget", 2))
