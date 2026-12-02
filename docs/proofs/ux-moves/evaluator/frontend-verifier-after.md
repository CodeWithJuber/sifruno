# Move a website here: visual and accessibility review
Screenshots (light/dark/RTL, 1440 and 390) are in this folder: chooser-*, choice1/2/3-*, copied-*, failed-*, refused-*, locked-*.
Method: agent-browser (Chrome) with the supplied session; no form submitted, only card opens and Back.
Verdict: no blocking defects. Two small ASSERT items (target size, mid-word wrap). Rest is advice.

## ASSERT
1. Disclosure summaries are under 24px tall (WCAG 2.5.8): "Technical details" 126x20 and 108x16, "Look at the copy before Cutover" 20, "Steps" 20, "Activity" 20; same on all move pages, both widths. Fix: min-h-6 (24px) or py-1 on summary.
2. Mobile 390, copied move DNS table: "staff43178.proof.test" and the IPs break mid-token ("staff43178.pr/oof.test", "SERVER_IP"). The table cells wrap at any char. Fix: let the table scroll horizontally (container already overflow-x-auto) with whitespace-nowrap on Name and Points to, or stack each record as a card.
3. No overflow found: scrollWidth equals clientWidth on every page, 1440 and 390, light and RTL.
4. Contrast measured: muted text #52666B is 6.05 on white, 5.25 on the inset panel, 5.65 on page bg; white on primary teal 4.91. All pass 4.5. Focus is a 2px teal solid outline (tab to a summary confirmed). Skip link is first; route is an ol labelled "The move's route" with sr-only ": done" states; headings go h1, h2 without skips.

## ADVISE (opinion)
- Locked page (race43178): the title says "is copied" and the next line says "Next: check the differences", while the lit route point is Cutover (locked). Two times show ("checked 8:38 PM" top, "8:29 PM" in comparison) with no label of which is which. Consider a title like "Copied, Cutover is locked" and one time.
- Failed/refused pages: the primary "Start a new move" is correct as the single action. The refused message is long and carries file names and "(Technical details says why for each)"; consider shortening, the rest folded.
- Copied page: the DNS panel is dense (table, copy block, two numbered lines, a paragraph) above the one primary action, which sits at the bottom after two folds; "Open the website's page" being primary while "Point DNS" is the real next step may compete. The route line's done segments are not coloured (all grey), so the line shows no progress; only the nodes do.
- The wizard step trail on the three first screens (Connect, Confirm the key, Choose, Copy and compare, Cutover; 5, 4 and 6 steps) uses different words than the move's route (Old server, Copy, Compare, Cutover). Fine as wizard vs. route, but the vocabulary differs.
- Cards: chooser grid ends at ~1304px while the intro line runs wider; the move column leaves a large empty area under the aside at 1440. Backup upload uses the native file input look, plainer than the other fields.
- Dark: the DNS inset panel is the same tone as the card (light mode has a tinted inset), so the grouping is weaker; border only. Sidebar and page share nearly the same dark tone.
- Status dot is 8px; state is also in text, so no colour-only problem.

## Good
- Acts first: three plain choices, one short line each, "How this works" folded. One primary per screen, Back as a ghost button.
- Route and status light (dot, state, "checked HH:MM") implemented as designed, with icons for done, stopped, locked, not colour alone.
- RTL: route reverses (Old server at the right), arrows and disclosure triangles mirror, aside moves to the left, no overflow. Logical properties are in use (after:start-1/2, ps-6, text-start). Punctuation in English strings under dir=rtl is expected.
- Dark theme legible on both pages; 390 layouts stack cleanly, hamburger and 36px-class buttons.
