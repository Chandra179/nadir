import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import TurnCard from "./TurnCard";
import type { Turn } from "../../lib/api-contract";

const turn: Turn = {
  query: "What is the formula?",
  session_id: "session-1",
  top_k: 5,
  generate: true,
  results: [{ file_path: "notes.md", line_start: 4, score: 0.9, text: "<script>not markup</script>" }],
  count: 1,
  elapsed_ms: 10,
  from_cache: false,
  answer: "The answer is grounded in the document.",
  has_answer: true,
  streaming: false,
};

describe("TurnCard", () => {
  afterEach(() => cleanup());

  it("keeps general answers and upload requests free of search traces", async () => {
    const pick = vi.fn();
    const props = { ...turn, results: [], count: 0 };
    const { container, rerender } = render(<TurnCard turn={{ ...props, answer_mode: "general" }} onEdit={vi.fn()} />);
    expect(screen.getByText("The answer is grounded in the document.")).toBeVisible();
    expect(screen.queryByText(/Nadir|General AI/)).toBeNull();
    expect(container.querySelector('img[src="/nadir-fold.svg"]')).toBeNull();
    expect(screen.queryByText("Retrieval and generation details")).toBeNull();
    rerender(<TurnCard turn={{ ...props, answer_mode: "upload" }} onEdit={vi.fn()} onAddFiles={pick} />);
    await userEvent.click(screen.getByRole("button", { name: "Add files" }));
    expect(pick).toHaveBeenCalledOnce();
    expect(screen.queryByText("Search")).toBeNull();
  });

  it("shows neutral progress while the turn request is pending", () => {
    render(
      <TurnCard
        turn={{ ...turn, answer: undefined, has_answer: false, results: [], count: 0 }}
        pending
        onEdit={vi.fn()}
      />,
    );

    expect(screen.getByText("What is the formula?")).toBeInTheDocument();
    expect(screen.getByText("Thinking…")).toBeInTheDocument();
    expect(screen.queryByText("No matching chunks.")).not.toBeInTheDocument();
  });

  it("shows a short message with expandable search details for an empty result", async () => {
    const user = userEvent.setup();
    render(<TurnCard turn={{ ...turn, answer: undefined, has_answer: false, results: [], count: 0 }} onEdit={vi.fn()} />);
    expect(screen.getByText(/matching passage/)).toBeVisible();
    expect(screen.getByText("No matching chunks.")).not.toBeVisible();
    await user.click(screen.getByText("Search details"));
    expect(screen.getByText("No matching chunks.")).toBeVisible();
  });

  it("keeps retrieval inspection available below an answer", async () => {
    const user = userEvent.setup();
    render(<TurnCard turn={turn} onEdit={vi.fn()} />);
    expect(screen.getByText("Search")).not.toBeVisible();
    await user.click(screen.getByText("Retrieval and generation details"));
    await user.click(screen.getByText("Search"));
    expect(screen.getByRole("button", { name: /Inspect$/ })).toBeVisible();
  });

  it("hands the trace area to the answer after streaming starts", () => {
    render(
      <TurnCard
        turn={{ ...turn, answer: "Partial answer", streaming: true }}
        onEdit={vi.fn()}
      />,
    );

    expect(screen.getByText("Partial answer")).toBeInTheDocument();
    expect(screen.queryByText(/Selecting relevant evidence/)).not.toBeInTheDocument();
  });

  it("renders model text as text and copies the answer", async () => {
    const user = userEvent.setup();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

    render(<TurnCard turn={turn} onEdit={vi.fn()} />);

    expect(screen.getByText("<script>not markup</script>")).toBeInTheDocument();
    expect(document.querySelector("script")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith(turn.answer);
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  it("links inline citations to admitted evidence independently of retrieval rank", async () => {
    const user = userEvent.setup();
    render(<TurnCard turn={{
      ...turn,
      answer: "Use the admitted formula [2]. Unverified marker [7].",
      citations: [{ number: 2, retrieval_rank: 1, file_path: "formula.md", line_start: 12, chunk_index: 8, text: "x = <formula>\n[truncated]", truncated: true }],
    }} onEdit={vi.fn()} />);

    const link = screen.getByRole("link", { name: "Source 2: formula.md, line 12" });
    expect(link).toHaveTextContent("[2]");
    expect(screen.getAllByRole("link")).toHaveLength(1);
    const target = document.getElementById(link.getAttribute("href")!.slice(1));
    expect(target).toHaveTextContent("[2] formula.md · L12");
    expect(within(target!).getByText("x = <formula> [truncated]")).not.toBeVisible();
    await user.click(link);
    expect(within(target!).getByText("x = <formula> [truncated]")).toBeVisible();
    expect(within(target!).getByText("Retrieved #1 · Excerpt shortened")).toBeVisible();
    expect(screen.getByRole("button", { name: "[2] formula.md · L12" })).toHaveAttribute("aria-expanded", "true");
    expect(document.querySelector("formula")).toBeNull();
  });

  it("keeps legacy answer markers as text and offers the saved retrieved passages", async () => {
    const user = userEvent.setup();
    render(<TurnCard turn={{ ...turn, answer: "An old answer [1]." }} onEdit={vi.fn()} />);

    expect(screen.getByText("An old answer [1].")).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    await user.click(screen.getByText("Retrieved passages"));
    expect(await screen.findByText("This saved answer has no citation mapping.")).toBeVisible();
    expect(screen.getByText("notes.md · L4")).toBeVisible();
  });

  it("opens each mapped source in a grouped citation and leaves unknown numbers unlinked", async () => {
    const user = userEvent.setup();
    render(<TurnCard turn={{ ...turn, answer: "A combined claim [1, 7, 2].", citations: [
      { number: 1, retrieval_rank: 1, file_path: "one.md", line_start: 1, chunk_index: 0, text: "First evidence" },
      { number: 2, retrieval_rank: 2, file_path: "two.md", line_start: 2, chunk_index: 0, text: "Second evidence" },
    ] }} onEdit={vi.fn()} />);
    expect(screen.getAllByRole("link")).toHaveLength(2);
    await user.click(screen.getByRole("link", { name: "Source 2: two.md, line 2" }));
    expect(screen.getByText("Second evidence")).toBeVisible();
    expect(screen.getByText(/A combined claim/)).toHaveTextContent("A combined claim [1, 7, 2].");
  });

  it("keeps citation targets unique across turns and stable while streaming", () => {
    const cited = { ...turn, citations: [{ number: 1, retrieval_rank: 3, file_path: "one.md", line_start: 4, chunk_index: 0, text: "Evidence" }], answer: "Partial [1]", streaming: true };
    const { rerender } = render(<><TurnCard turn={cited} onEdit={vi.fn()} /><TurnCard turn={cited} onEdit={vi.fn()} /></>);
    const before = screen.getAllByRole("link").map((link) => link.getAttribute("href"));
    expect(new Set(before).size).toBe(2);
    rerender(<><TurnCard turn={{ ...cited, answer: "Complete answer [1]", streaming: false }} onEdit={vi.fn()} /><TurnCard turn={cited} onEdit={vi.fn()} /></>);
    expect(screen.getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual(before);
  });
});

it("shows executed searches and separates unused passages from answer sources", async () => {
  render(<TurnCard turn={{ ...turn, rewritten_query: "policy scope", retry_query: "policy limits",
    answer: "Policy [2].", citations: [1, 2].map((number) => ({
      number, retrieval_rank: number, file_path: "policy.md", line_start: number, chunk_index: number, text: "policy", truncated: false,
    })) }} onEdit={vi.fn()} />);
  const disclosure = screen.getByRole("button", { name: "1 source · 1 passage" });
  expect(disclosure).toHaveAttribute("aria-expanded", "false");
  await userEvent.click(disclosure);
  expect(within(screen.getByLabelText("Answer sources")).getAllByRole("listitem")).toHaveLength(1);
  await userEvent.click(screen.getByText("Retrieval and generation details"));
  expect(screen.getByText(/policy scope/)).toBeVisible();
  expect(screen.getByText(/policy limits/)).toBeVisible();
  cleanup();
});

it("formats Markdown and leaves citation-like code and untrusted images inert", () => {
  const answer = "**Confirmed** [1]\n\n- See `data[2]`\n\n![image](https://example.org/pixel)\n\n<script>alert(1)</script>";
  const citations = [1, 2].map((number) => ({ number, retrieval_rank: number, file_path: "test.md",
    text: "Source text", line_start: number, chunk_index: number, truncated: false }));
  const { container } = render(<TurnCard turn={{ ...turn, answer, citations }} onEdit={vi.fn()} />);
  expect(container.querySelector("strong")).toHaveTextContent("Confirmed");
  expect(container.querySelector("li code")).toHaveTextContent("data[2]");
  expect(container.querySelector("img,script")).toBeNull();
  expect(screen.getByRole("button", { name: "1 source · 1 passage" })).toBeVisible();
  cleanup();
});
