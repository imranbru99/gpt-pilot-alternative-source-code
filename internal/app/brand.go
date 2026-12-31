package app

import "github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"

// Brand is the product description used on every page.
var Brand = platform.Brand{
	Name: "Cairn", Tagline: "Small steps, each one marked",
	Description: "Cairn is a self-hosted logbook and co-pilot for building software in small, checked steps. Every step has an aim, a patch you accept place by place, a check, a result and a way back.",
	Repo:        "https://github.com/imranbru99/gpt-pilot-alternative-source-code",
	Features: []platform.Feature{
		{Icon: "list", Title: "One step at a time", Text: "A step is small enough to review: what changes, why, and how somebody else can check it. Only one is open, so everybody knows what the project is doing."},
		{Icon: "check", Title: "Yes or no for every place", Text: "A patch is shown by file and by place. Accept three, refuse the fourth. If the file has changed in the meantime, you see what stands there now."},
		{Icon: "cpu", Title: "Checks run on your computer", Text: "The companion runs only commands you wrote into a file of your own, and only after you typed yes. The server can ask for them by name and cannot change them."},
		{Icon: "search", Title: "Error output, read by rules", Text: "Go, Python, JavaScript, Java and most compilers: what failed, in which file and line, and what usually causes it. No model needed."},
		{Icon: "share", Title: "A trail for every fault", Text: "Observation, suspicion, experiment, result. What was tried once is refused the second time, with what came out of it."},
		{Icon: "clock", Title: "Back to any state", Text: "Every accepted place makes a state of all files. Go back to any of them, byte for byte, and forward again. Nothing is overwritten."},
		{Icon: "home", Title: "Where were we?", Text: "Pause with one sentence. Whoever comes back sees it first, with the open step, what is missing, what others did, and the next thing to do."},
		{Icon: "users", Title: "A second pair of eyes", Text: "A review counts for exactly the files that were reviewed. Change one line afterwards, and the step asks for another look."},
		{Icon: "brain", Title: "A model only proposes", Text: "Connect one if you like. It sees the files you released and nothing else, every request can be read afterwards, and each proposal waits for a person."},
		{Icon: "shield", Title: "Secrets stay at home", Text: "Key files never leave your computer, a file with something like a password is not shown to a model, and output is masked twice."},
		{Icon: "chart", Title: "Time and cost by step", Text: "Clocks for people, costs of requests, and ceilings for both. A request that could go over a ceiling is not sent."},
		{Icon: "file", Title: "A report you can keep", Text: "Steps, patches, checks, trails and decisions as Markdown, every state as ZIP, every difference as a patch that git can read."},
	},
	FAQ: []platform.QA{
		{Q: "Does the server run my code?", A: "No, never. It stores files, patches and results. Commands run on the computer of a developer, by the companion, after a yes typed there. The server has no way to send a command: it can only ask for a check by its name."},
		{Q: "What is the companion?", A: "A single program without dependencies, written in Go, in the same repository. It sends your files, brings accepted changes back, and runs the checks you allowed in the file .cairn/checks. You can work without it, with ZIP files and patches."},
		{Q: "Do I need a language model?", A: "No. Steps, patches, checks, trails, reviews, states and reports are plain rules. People write the patches. If you connect a model, it can also propose steps, patches and suspicions. Any service with an OpenAI-compatible address, or a local one, will do."},
		{Q: "What does the model get to see?", A: "The words of the project and the files somebody released for it. Files on the list of exceptions cannot be released, and a file with something that looks like a secret is held back. Each request is kept, so you can read exactly what was sent."},
		{Q: "Can a text in my code give the model orders?", A: "It can try. The model has no tools: all it can return is a proposal in a fixed form, limited to files it was shown. Accepting, checking, reviewing and finishing are things only people can do."},
		{Q: "Does it replace git?", A: "No. Cairn is about the work between two commits. When a step is done, take the difference as a patch or fetch the files with the companion, and commit them where your code lives. The folder .git is never touched."},
		{Q: "What happens when two people accept at once?", A: "One of them is first. The other is told which places were decided already, and by whom. No place goes in twice, and no line is lost."},
		{Q: "How large can a project be?", A: "4,000 files, 48 MB in all, 2 MB for a file. Folders that a build makes again, such as node_modules, stay away by themselves."},
		{Q: "Is it connected to GPT Pilot?", A: "No. Cairn is independent software. It shares one idea with GPT Pilot, building an app step by step with a developer who checks each one, and is not made or endorsed by its authors."},
	},
	Plans: []platform.Plan{
		{Key: "free", Name: "Pebble", Blurb: "For your own projects.", Limits: map[string]int64{"projects": 3, "requests": 40, "seats": 3}, Perks: []string{"3 open projects", "40 requests to a model a month", "Unlimited steps and states", "3 members"}},
		{Key: "team", Name: "Marker", Blurb: "For a team that reviews.", Price: 1900, Limits: map[string]int64{"projects": 40, "requests": 2000, "seats": 20}, Perks: []string{"40 open projects", "2,000 requests to a model a month", "Unlimited steps and states", "20 members"}},
		{Key: "large", Name: "Summit", Blurb: "For organisations.", Price: 7900, Limits: map[string]int64{"projects": -1, "requests": -1, "seats": -1}, Perks: []string{"Unlimited projects", "Unlimited requests to a model", "Unlimited steps and states", "Unlimited members"}},
	},
	Nav: []platform.NavItem{
		{Href: "/app/projects", Label: "Projects", Icon: "folder", Min: "viewer"}, {Href: "/app/reader", Label: "Read an error", Icon: "search", Min: "viewer"}, {Href: "/app/causes", Label: "Known causes", Icon: "book", Min: "viewer"}, {Href: "/app/patterns", Label: "Step patterns", Icon: "layers", Min: "viewer"},
	},
	Metrics: map[string]string{"requests": "requests to a model"},
	About: []string{
		"A cairn is a small pile of stones beside a mountain path. Each walker adds one. It says: somebody stood here, and the way was good up to this point.",
		"Software gets lost between such points. A large change goes in at once, something breaks, and nobody knows which of the forty files did it. Cairn keeps the points close together. You set out from a state that works, change one thing, look at every place, check it, and leave a mark. If the next stretch is wrong, the last mark is never far.",
	},
	DocsIntro: "Plan steps, propose patches, write notes and read results from your own programs. Accepting a place, reviewing and finishing a step are done by people in the browser, never through the API.",
	Post: platform.Post{
		Title:   "How small is a small step?",
		Summary: "Three questions to ask before you open the editor, and an afternoon with a tide table that shows why they pay off.",
		Body: `Everybody agrees that changes should be small. Ask how small, and you hear a number of lines. That is the wrong measure. Three hundred lines that rename one thing are a small step. Four lines that change how money is rounded are not.

The first question is: can I say how to check it, before I begin? If the answer is a sentence that a colleague could follow, the step is probably small enough. "The table shows the next high tide, also when it is after midnight" is such a sentence. "The tide module is better" is not. When no sentence comes to mind, the step is really two or three, and the first of them is to find out what you want.

The second question is: if it goes wrong, what do I take back? The honest unit of work is whatever you would throw away together. If you repair a fault and tidy up the file on the way, you cannot take back the tidying without losing the repair. Do the tidying first, check that nothing changed, and mark the point. Then repair.

The third question is: what will I know afterwards that I do not know now? A step that teaches you nothing can often be joined with its neighbour. A step that would teach you two things should be split, because when it fails you will not know which of the two was wrong.

Here is how that looks in practice. The demo project of Cairn shows ferry departures by the tide. One evening the board was empty after ten o'clock. The tempting change was to rewrite the search. Instead one step only added a test with a time shortly before midnight. It failed, as it should. The next step was four lines: go through the whole week, not only today. The test still failed. That was useful, and it was easy to understand, because only four lines were new: the ferries of tomorrow were compared with the time of today.

What saved the time was not discipline, and certainly not talent. It was that the last good state was ten minutes away and not three days. Mark your points while the path is still good. When you need them, it is too late to begin.`,
	},
}
