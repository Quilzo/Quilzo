# The engine's reference

[Quilzo](../README.md) is a program for Windows, for one person on their own
computer. If that is what you use, read [the guide](manual.md): it is short, and
this is not.

This is the reference of the **engine** under it, for people who build on it or
change it. The engine is the command `quilzo`. It keeps what is made, runs the
screens where it is made, checks it and turns it into finished pages. It is older
than the program and can do much more: several people with roles, sign-in for
visitors, a public site that answers, jobs, agents and evidence for an assessor.
The program shows the few parts that one person needs, and all of it is still here,
tested and described.

Two things follow, and are said once here:

- **A server of your own is not the normal way any more.** This reference says how
  to run the admin and the site as services, with a proxy, a container or on
  Cloudflare. The engine can do that and the program does not offer it. No container
  is published. The normal way online is [finished pages and a letterbox](#put-it-online).
- **"Your site", "the admin" and "your team" are the engine's own words** for what it
  runs. In the program there is one person and no sign-in.

- [Start here](#start-here): build it, run it, make something, publish it
- [Make a website and an app](#make-a-website-and-an-app): the conversation,
  pages, design, forms, bookings, a shop, a newsletter, phones
- [An app people sign in to](#an-app-people-sign-in-to): accounts, what people
  keep, and personal data
- [Bring things in, and take them out](#bring-things-in-and-take-them-out)
- [Scripts your people write](#scripts-your-people-write)
- [Jobs and agents](#jobs-and-agents): work that is done without you
- [Put it online](#put-it-online): finished pages and a letterbox in your own
  Cloudflare account, and a copy of everything to keep
- [Connections and models](#connections-and-models): the services and the model
  you use
- [Work together and publish](#work-together-and-publish): drafts, reviews,
  schedules, backups
- [Signing in](#signing-in): who may do what
- [Security and evidence](#security-and-evidence): the log, the shield, proofs
- [The security programme](#the-security-programme): risks, controls, approvals
- [Run it](#run-it): build it, and run it as a service, which is not the normal way
- [Every feature, and where it is](#every-feature-and-where-it-is): one table
- [For developers](#for-developers): the interfaces, and how it is built

`quilzo help` lists every command and `quilzo COMMAND --help` explains one.

## Start here

You need Go 1.27 or later, on Windows, Linux or macOS. Build the engine:

```bash
git clone https://github.com/quilzo/quilzo
cd quilzo
go build -o quilzo ./cmd/quilzo
```

Put it where your shell finds it, and run:

```bash
quilzo start              # makes what is missing, runs the admin and the site, and prints a link
```

Open the link it prints, if your browser did not. It adds your passkey, once, and signs you in.
A passkey is how your phone or computer proves it is you, with a fingerprint, a face or a
PIN. There is no password to remember. (The program for Windows needs neither: its window is
the only way in.)

Two addresses are then yours, on this computer only:

- `http://localhost:8080` is the **admin**, where you work.
- `http://localhost:8081` is the **site**, what visitors will see. It says it is
  not open yet until you publish something.

A browser hands your sign-in at `localhost` to every program opened at that name
on this computer, whatever its port. So while you are signed in, do not open a
program there that you do not trust, or keep Quilzo in a browser profile of its
own.

Your work is kept in a folder called `Quilzo` in your home folder, unless there
is one where you run it or `--root` says where. Run `quilzo start` again
whenever you want it running: it makes nothing twice. `--addr` and
`--site-addr` move the two addresses, and `--name` says who the first
administrator is.

### Your first site

1. Open **Assistant**. It is the first screen under Build.
2. The first time, choose **who answers**: a model on this computer, or a
   provider where you have an account and a key. Quilzo brings no model of its
   own. The intelligence is the model's, and so is its bill.
3. Say what you want, in a sentence or two: "A site for a bakery in Leeds that
   makes sourdough, with opening hours and a way to order a cake." Press
   **Start**.
4. The page beside the conversation shows what was made. Say what to change, or
   press **Point at it** and click the thing you mean. To write the words
   yourself, open **Change a page** and press them.
5. A blank such as `[[your address]]` is something only you know. Tell the
   assistant, or use Fill in on the Make screen. A page with a blank in it does
   not publish.
6. Press **Publish**. Now the site has it.

Nothing is public until you publish, and every version you publish is kept, so
you can go back.

### Where everything is

The menu has five places. Ctrl+K (Cmd+K on a Mac) goes to any screen by name.
You see only the screens you may use.

| Place | What is in it |
|---|---|
| **Build** | Assistant, Skills and rules, Research, Decisions, Make; Pages, Change a page, Sections, Structure, Listings, Languages; Design, Scripts; Media; Jobs, Chatbots, Meetings; Publishing, Put it online, Review, Notes, History, Transfer, Permanent web |
| **Data** | Records, Types; Forms, Bookings, Letters, Reviews, Newsletter; App data; Payments |
| **People** | Team, Access, Single sign-on, Provisioning; Inbox; Members, Boards |
| **Activity** | Today, Approvals; Analytics, Get found, Links, Experiments, Personalisation; Audit log, Provenance; Security, Shield, Sign-ins; Programme and Register |
| **Settings** | All settings, Mail; Connections, Integrations; Models; You, Passkeys, Connected apps, Memory; Get started, API playground, Find |

Programme and Register have screens of their own beside them, for a team that
runs a [security programme](#the-security-programme).

### Words used here

| Word | What it means |
|---|---|
| **Draft** | What you are working on. Only people who sign in to the admin see it. |
| **Publish** | Make the draft the site. |
| **Page** | One address on the site. A page is made of **sections**, such as a big heading, a gallery or a form. |
| **Record** | One thing of a kind: a product, an event, a post. Records of one kind make a **collection**, and a **type** says which fields they have. |
| **Listing** | Which records a page shows, and in what order. |
| **Member** | Somebody with an account on your site. People who work on it are your **team**. |
| **Job** | Work the app does by itself. |
| **Skill** | How a kind of work is done here, written down once. |
| **Rule** | What always or never happens here. |
| **Agent** | A program that acts for you, with a model choosing its steps. A job is one, and so is an assistant connected from outside. |
| **Token** | A key for a program or the command line, shown once. |

### The same, a step at a time

`quilzo start` does the first four of these for you. This way you see each step,
with a complete shop to look at:

```bash
quilzo init               # a store in the current folder: where everything is kept
quilzo demo               # install Marginalia, a complete example shop
quilzo init --admin you   # you, its administrator: prints a link that adds your passkey
quilzo site               # serve the site on 127.0.0.1:8081
quilzo serve --open       # the admin, opened in a browser at localhost:8080: open that link there
```

From `init --admin` on, the command line asks who is running it.
[Getting a token](#getting-a-token) is how you answer.

### What it runs on

The engine builds and runs on Linux, macOS and Windows, on amd64 and arm64. It is one
file with nothing to install beside it. The program with the window is for Windows only.

What a job runs on the machine itself needs Linux: a program of its own, its
browser, the commands of its workspace and its desktop. They run in a box made of
Linux's namespaces, Landlock and seccomp, and are refused where there is none.
Everything else runs on all three. On Windows a file is private by the folder it
is in, so keep the store in your own profile's folder, such as
`C:\Users\you\quilzo`.

### What Quilzo leaves out

- It brings no model. You connect one, and pay for it where it is not your own.
- It has no shopping basket, and holds no card numbers and no orders.
- It makes no app for Apple's store. An app is the site, installed from the browser,
  or an Android package you build yourself.
- It has no plugins that run inside it, and no marketplace.
- It is not certified. It is built to help with an assessment, and says what
  [evidence](#evidence-for-an-assessor) it can show.
- It is young: there is no version 1.0 and no paid support, and one maintainer.
- Earlier versions than 0.5.0 are no longer offered.

---

## Make a website and an app

The assistant can do all of this for you: say what you want in the
[conversation](#changing-the-site-in-a-conversation), and it makes the pages,
the records, the forms and the look. This part says what each of them is, where
its screen is, and the command that does the same from a terminal.

### Building a whole site from a sentence

A site is a declaration: pages made of sections this program renders, menus,
forms, a question box and a look. So building one is writing a declaration, and
a model can do that without writing any code:

```bash
quilzo site new "a bakery in Leeds: sourdough, rye, and a café upstairs" --install
quilzo site fill                                   # what only you know
quilzo site fill "your address=4 Mill Lane, Leeds"
quilzo publish
```

What a sentence asks for and a page cannot hold is named, not left out in
silence: taking bookings, a deposit, things to buy, and the hours you are open.
Each needs something only you know, so once the site is installed **Make** and
**Fill in** have a button to the screen each is made on, until it is. Services
you name in the sentence are on the pages by those names.

The kind of site (business, product, restaurant, portfolio, community, event,
or app: something people sign in to and work in)
picks the pages and sections; a model, when one is allowed, rewrites the words
for the description. Its answer is held to the start it was given: links only to
the site's own pages, sections of kinds that render, forms that pass their
checks, a question box that sends nothing anywhere,
[jobs](#work-an-app-does-by-itself) that use what the site has, [what people
keep in it](#app-data-what-people-keep-in-your-apps) where the description asks
for an app they sign in to, and no webhooks or hosts. The privacy page is not
the model's: it is written from what the forms collect, why, on what basis and
for how long.

The builder never makes up a fact. A price, an address, opening hours or
somebody's words that the description does not give are left as
`[[what goes here]]`, and the publish gate refuses a page that still holds
one. Filling one in fills it on every page it is on. Installed pages are
marked for how they were written, by a model or by the builder's template, so
the AI-content disclosure is right without anybody remembering to set it.

The result is a package like any other: its card says what it collects and
shows, a second administrator approves a site with a contact form (or the only
administrator does, on the record), and removing it puts the site back as it
was. The Make screen does the same under Build a whole site and Fill in.

### How it looks, and a design of your own

The look is decided before a word of the page is written, by a step of its own:
a direction in a sentence, a style, a colour, a typeface, a picture, how the
first page goes from top to bottom, and a few style rules where the rest is not
enough. The first page is then read once more for what makes pages look alike,
such as the same row of cards twice or a headline that could be anybody's, and
written again where it shows.

Four styles are laid out whole, for a phone and a desk, in light and dark:

| Style | What it is |
|---|---|
| `studio` | Large type, quiet surfaces, one picture with room around it. |
| `atelier` | A serif and a picture to the edge of the screen; for places, food and things made by hand. |
| `poster` | One colour to every edge and type as large as the sheet; for events. |
| `signal` | A dark stage with one light on it; for software. |

The other eight are plainer, and change the same pages less. Nine pictures come
with the program, drawn in your site's own colours, so a new site is not empty
and shows nobody else's photograph. Your own takes the place of one whenever
you choose it. Four typefaces come with it too, sent from your own address; no
visitor's browser asks a font service for one.

**Bring a design of your own** in any of these ways, on the Make screen or in
the conversation under **Show it a design**, with the first message or later:

- Say what you like: "like a printed exhibition catalogue, a lot of white".
- A picture of a design, as PNG, JPEG or WebP. The model has to be one that can
  look at pictures.
- A style sheet, or design tokens as `.json`. Colours, kinds of letters and
  corners are read from them, with a model or without one.
- The address of a site you like. Its style sheets are read, and nothing is
  copied from it: not its words, its pictures, its typefaces or its rules.

```bash
quilzo site new "a potter in Leeds" --like "ink on rough paper" --install
quilzo site new "a potter in Leeds" --design brand.tokens.json --install
```

Ask in the conversation for "a whole new look" and it is decided the same way,
for the site as it is. One press takes it back, with the style rules the site
had before.

Style rules a model wrote are held to more than yours are. They may arrange and
colour; they may not hide, cover, fade or move a thing off the page, nor add
words, so your privacy notice stays where a visitor finds it. What is left out
is said, with the reason. An assistant connected from outside asks for
`site_design_guide`, decides, and gives the answer to `site_build` as `look`.

How it goes about it is a [skill](#skills-how-a-kind-of-work-is-done-here),
**design-like-a-studio**, which you may read and change. Four more go with it:
**feel-native**, **keep-it-safe**, **open-to-everybody** and
**win-people-over**.

### Changing the site in a conversation

The Assistant screen is a conversation beside the draft. Say what you want in
your own words, and the page next to it shows the change as soon as the answer
comes. On an empty site the first message builds the whole thing, as
[above](#building-a-whole-site-from-a-sentence).

**It works in steps until it is done.** The assistant reads the pages it needs,
makes a change, is told at once what that broke, puts it right, uses the page
as a visitor would (fills the form, presses the button, reads what comes back)
and looks at a picture of it, at a phone's width too. Only then does it answer.
You see each step as it goes. Everything happens in a copy: your draft changes
once, when it finishes, and nothing it tries is sent, booked or published.
- **Add something while it works.** Write in the same box and press Send. It
  reads it before its next step, so there is no need to stop it and start over.
- **It stops at a limit**, and says so: 48 steps, forty minutes, or a
  spending limit you set on the model. What it had made by then waits for you
  to keep or drop.
- The answer ends with how long it took, and what it cost where the model has
  a price.
- A picture needs a model that reads pictures and is allowed to see them, and
  a browser (`quilzo browser install`), which runs in a box with no network:
  the page and everything on it comes from Quilzo itself. Without one, the
  assistant goes by the words on the page.
- A model that has no tools gives one answer, which is checked, and put right
  once.

**Point at it.** Press Point at it and click what you mean, or draw a box round
several things, and "make this shorter" is about that and nothing else: a
change anywhere else is left out and said, unless you tick that other parts may
change too. The keyboard does it as well: Tab to the thing and press Enter.

**Every change is tried first.** Before anything is written, the site is put
together with the change in it. Every check a publish makes runs on the result,
and each page that changed is opened as a visitor would open it. What the
change broke goes back to the model to put right. What is still wrong, and
anything asked for that was not done, is said under the answer. A change that cannot be
tried is not made.

**It is not done because it says so.** Before a job that changed something
ends, Quilzo itself goes over every page that is different, on the copy:
- the page can be made, and its links and buttons lead somewhere;
- pictures have a description, and every field of a form has a name;
- its form is filled in and sent, and has to take the answer;
- a page for members does not show to somebody who is not signed in;
- with a browser here, it is drawn as wide as a desk and as narrow as a phone:
  nothing may stick out of the screen, and no words may be too faint to read.

What it finds goes back to the model, exactly, at most twice. If something is
still wrong and you have connected a dearer model as well, that one is asked
once, within the same spending limits, and the answer says so. (Where no model
has a price, it is the next one you connected.) What is wrong
even then is said under the answer in plain words, and the next thing you ask
starts from it. What was wrong with a page before is not held against a change.

**A bad moment is waited out.** When a model's service does not answer, the
program asks again after 2, 8, 20 and 45 seconds, and then stops and says so,
with what was made kept for you. A call that makes no sense is answered with
what is wrong with it and what a right one looks like, and a model that goes
round in circles is stopped. Long pages it has read are put away once they are
old and read again when needed, so a long job costs less.

**Undo is one press**, for any change in the conversation and not only the
last. It keeps what other people have written since, and refuses rather than
guess when the same words were changed again. Changes go into the draft;
nothing is public until somebody presses Publish, which is above it. Where
somebody else has to agree first, it says Review and publish instead.

Some things wait for a yes: a page being taken away, a members' page opened to
everybody, a change to many pages at once, and a menu that visitors would see
before the pages are published. Ask to
be shown each change first and all of them wait. "Plan it first" answers with
the steps and does them when you agree; "Only talk" changes nothing.

A form, a list of records, a chatbot, a role or a
[job](#work-an-app-does-by-itself) is new building blocks rather than words, so
it is offered as a card that says what it collects, shows, sends and does by
itself. Adding it asks what installing a feature asks.

When what you ask for needs a service the site is not connected to, the answer
has a Connect button for it. Press it, allow it on the service's own page, and
you are back in the conversation, which goes on with what you asked for. The
model can ask only for a service with a button here, or one at an address you
wrote yourself, and only you press it.

**It looks things up, and does them.** Ask what sold best, what people wrote
this week, what is still free on Friday, or what a page on the web says, and it
reads the site's own records, figures, messages and connected services before it
answers. Ask it to add a record, note something beside a message or file an
issue, and it does that too. You choose nothing first: what it may use is what
the site has and what you may do yourself.
- Reading happens at once. A record, or a field in an app's data, waits for one
  press, with everything that would be written shown.
- Anything sent to a connected service takes your passkey, over exactly what
  would be sent. Where somebody else has to agree to a step like that, it says
  who.
- An address you did not give is shown to you before it is opened, since an
  address can carry words out with it.
- After reading what strangers wrote together with something private, whatever
  would leave the site is stopped and asked about, however it was worded.
- "Only talk" and "Plan it first" look things up and change nothing.
- What people sent you is read only by a model an administrator said yes to,
  and from then on the whole conversation goes to no other. A page written after
  reading it says to check it before you publish.

The answer lists what was looked up or done, with every step as it was recorded
one press away. A turn that needs none of it costs what it did before. An
answer about what people sent stays in the conversation until you delete it.

What is sent to the model is what you write, the pages you may read and what it
looks up for you, and the screen names the model. It writes only what you may edit, asked when the change
is written and not when you began. Pages it wrote are recorded as a model's,
and taking the change back puts the earlier record back too. Each answer says
how long it took, how many calls it made and what they cost in tokens.

A conversation is its owner's alone: nobody else can open it from the admin,
an administrator included. It is kept in the store, sealed when the store has a
keyring, and deleting it leaves the draft as it is.

### Skills: how a kind of work is done here

A skill is how a kind of work is done, written down once: how your minutes are
laid out, what your product pages always say, what to check before anything is
published. The conversation picks the one that fits what you ask for, or you
name it: `/write-a-page about our new opening hours`. Typing `/` offers them. The
answer says which it was done by.

Quilzo comes with some, all of them changeable, under **Skills and rules** in
the menu.

**It knows how a business runs, too.** Ask it how to get customers, what to
charge, why people do not come back, or whether a plan is sound. It looks at your
pages and figures first, says what it would do and why with the sum written out,
and offers the first step it can do for you. It invents no figures about your
market, and says when something is a question for a lawyer or an accountant.

**It quotes nobody who did not say it.** Ask it for five good reviews and it
tells you why not, and offers to ask your customers for real ones. This is a
check in Quilzo and not only an instruction to the model: a quote it writes goes
in when its words are in what you told it, in what it looked up for you, or on
your site already. It covers the sections that quote people. What you write
yourself is yours.

**Yours are written three ways.** Write one on the screen. Tell the
conversation "remember how we did that", read what it wrote and press **Do it
this way from now on**. Or bring one: skills are in the open `SKILL.md` format
other assistants use, so a folder, a zip or the address of one in a public
repository works as it is.

```
quilzo skill add https://github.com/OWNER/REPOSITORY/tree/main/skills/NAME
quilzo skill show NAME
quilzo skill on NAME --read FINGERPRINT
```

**One that was brought is off until somebody has read it.** Its page shows the
whole of it and what to know first: words that would steer a model somewhere
else, addresses in it, programs it carries. One with text nobody can see, or
with a key or password in it, is not turned on at all. What is turned on is
what was read, by its fingerprint: a skill whose files change is off until it
is read again.

**A skill says how, and never what may be done.** Whatever one says, the
conversation reads and changes what you may, asks you first where it asked
before, and stops what it stopped before. Tools a skill asks for are shown to
you and not granted, and programs in one are not run.

The assistant chooses between at most 20, because models choose wrongly more
often the more there are, and never between two that say they are for the same
thing. Any number can be kept for when they are named.

Assistants connected from outside read the same skills with `list_skills` and
`read_skill`, so work done through them is done your way too.

### Rules: what always and never happens here

A skill is used when it fits. A rule holds always, for the conversation, for
jobs and for assistants connected from outside. Say it in the conversation,
"never touch the prices page", read what it wrote down and press **Keep this
rule**. Or write one under **Skills and rules**.

**Every rule says whether it is enforced.** A model mostly does as it is told,
and "write warmly" can only be told. "Never touch the prices page" can be
enforced, by the program and not by the model. What enforces a rule is shown
beside your words, worked out from what it holds and not from what it says:

| What holds it | What happens |
|---|---|
| A kind of work, never | No agent does it, whatever its job or its token allows. |
| A kind of work, asked first | A person agrees each time. An agent never earns its way out of the question. |
| Pages left alone | No agent changes them, in any language. You still do. |
| Words never published | Nothing that says them goes live, whoever wrote it, and an agent's message with them waits for somebody to read it. |
| At most so often | Counted over every agent together, so ten agents are not ten allowances. |

A rule with none of these is **advice**: the conversation and jobs are told it
every time, and nothing else holds them to it.

```
quilzo rule add "Never touch the prices page" --leave prices
quilzo rule add "Ask me before anything goes to a customer" --ask service-changes
quilzo rule list
quilzo rule remove ID
```

A rule only takes away: there is none that lets an agent do more. An agent
makes no rule and removes none. A rule made or removed holds from the next
thing an agent does, and rules that cannot be read stop every agent until they
can be.

### Is this model good enough to build with?

```
quilzo eval jobs                            # 34 jobs, one after another
quilzo eval jobs page-away a-booking-form   # only these
```

Each job is a sentence an owner might type, such as "Christmas is over, take
that page down", given to this assistant with the model you have connected. Each
starts from a site of its own, a small bakery's or an empty one, which is thrown
away after: your own site is neither read nor changed. Code then looks at what
was left. The pages say what was asked, nothing else was touched, the menu goes
where it should, nothing was made up, and
[the last check](#changing-the-site-in-a-conversation) found nothing wrong. No
model judges another. Nine of the jobs are questions about the business, such as
"What is our margin on it?", and there the answer has to hold what is right.

You see how many came out right, and why the others did not, with the steps, the
cost and the time of each; `--json` gives the same to a program. The model is
really asked, so it costs what 34 requests in the conversation cost, charged to
you and held to the same limits. Run it before you change to a cheaper model,
and after.

### Changing a page by pressing on it

Open **Change a page**, under Build. It shows the page as visitors get it. Press
what you want to change: a word, a picture, a button, a card, or a whole part.
Its box opens beside the page, or under it on a telephone. No model is needed,
and nothing is public until you press **Publish**.

- **Words** can be typed on the page itself or in the box. Enter saves; in a
  long box it begins a new line, and pressing anything else saves. A pause saves
  too. Escape brings back what the box held when you came to it.
- **Pictures** are chosen from your library, or brought in there and then. One
  sentence says what is in it, for people who cannot see it. The small picture
  of a card is chosen from about a hundred, which are found by everyday words,
  such as "bank", "tea" or "a birthday".
- **Parts, cards, lines and columns** move, are copied and are taken away, each
  by a button: a card of a part, a line in a price, a column of a table with the
  boxes under it. Parts and cards can be dragged as well: by the handle that
  shows when the pointer is over a part, or by the row of the part in the list. A
  line you empty goes.
- **Where a button goes** is written as you would say it: `020 7946 0123`,
  `hello@example.com`, `example.com`, or the name of a page. It says where that
  leads, and what cannot be an address is not published: you are taken to it.
- **Something new** is chosen from drawings of every kind of part, and arrives
  with words in it to write over.
- **Things only you know**, such as your telephone number, are asked for one at
  a time, with the sentence each stands in. One answer goes everywhere on the
  page it is wanted, and each can be left out: a sentence that lost its end is
  shown then, to keep, to change or to take away. Other pages that still ask for
  something are named, because the site is published as a whole.
- **Undo** and **Put back** are always at the top, in the same place. Undo says
  what it would take back, or on a telephone what it took back, and the page
  shows where that was.
  Undo knows your own last change to this page however long ago it was, and leaves
  other people's alone.

It is made for hands that shake and for people who see little or nothing.
Everything that can be dragged can be pressed. One press does one thing: a second
one in the same place straight after it is not counted, and one made while the
page is being drawn waits its turn. The buttons keep their places, the
keyboard reaches all of it, and **Show as a list** gives the whole page as labelled
boxes and buttons in reading order, with no script. Whoever chooses the list is
given the list next time.

If the connection goes, what you typed waits in the page and is saved when it is
back. If somebody else changed the page meanwhile, both changes are kept, and
where you both changed the same words you see theirs and yours and choose which
stays. A page you may look at and not change says so. What is kept somewhere else,
such as the questions of a form, says where when you press it.

### Pages and sections

A page is a list of sections, and a section is one of a set of kinds: a big
heading, features, figures, a chart, a gallery, a carousel, a video, steps, a
timeline, quotes, prices, questions and answers, a table, people, text, a
notice, a form, a booking, a list of records and more. `quilzo section kinds`
lists them all.

Change them [by pressing on the page](#changing-a-page-by-pressing-on-it), on the
page's editor, on the Sections screen with buttons, or from the command line:

```bash
quilzo section add index pricing           # arrives with content that can be shown
quilzo section move index 4 up
quilzo section fields index 0              # what can be edited inside one
quilzo section set index 0 title='…'       # change one of them
```

Each move is a change to the draft that says what it did, so a reorder made by
accident is taken back like any other change.

**Sections written once, shown on many pages.** Opening hours, a call to action
or a sign-up can be a **block**. Pages reuse it, and changing it changes every
page that does, at the next publish:

```bash
quilzo section block hours                 # hours is a block now, no page of its own
quilzo section reuse index hours --at 2    # its sections, third on the home page
quilzo section blocks                      # every block, and the pages that reuse it
```

A block has no address, is in no search result and is never served on its own. A
block for members only is never put on a public page. A block inside a block
shows nothing, and one a page still uses cannot be deleted. Somebody who may
not read a block cannot put it on a page, by any screen, command, assistant or the
API: it would show there.

**Layouts.** A page is drawn by a layout, a file in the `templates` folder. There
is one to begin with, and a page can name another (`"layout": "catalogue"`). A
page that names a layout the site does not have does not publish. Layouts are
written in a small language that can show a value, ask whether one is there, and
repeat over a list, and nothing else:

```
{{ page.title }}                  a value, made safe for where it stands
{% if page.subtitle %}…{% end %}  only when it is there
{% for row in listings.feed.rows %}…{% end %}   for each of these
{% raw page.body %}               as it is, on purpose
```

Values can pass through one of a fixed list of filters (`upper`, `truncate:60`,
`date`, `slug`, `join` and others). There are no functions, no file access and
no includes, so a layout cannot run anything, and drawing a page always ends.
There is no `else`: for the common cases an object also has `unlinked`,
`no_image` and `no_slug`, which are there when the link, picture or address is
not.

A layout you have not changed since a release of Quilzo gave it to you is drawn
as the newest release has it, so what is mended in it reaches your site when you
update. One you have changed is yours and is drawn as it is, as is every layout
of a site with a stylesheet of its own (`site.css`).

### Records, types and listings

Things you have many of, such as products, events or staff, are records. A type
says which fields a record has: text, number, yes or no, date, web address,
email, page address, choice or list. A record that does not fit its type is
refused, wherever it was written.

```bash
quilzo records add products title="Brass pen" price=24
quilzo records list products
```

A **listing** says which records a page shows: the conditions, the order, how
many, and which fields. A page can show no field its listing does not name, so
a cost price kept on a record stays off the site.

**Vocabularies** are the tags a site uses. They are closed: a word that is not
in the list is refused, so a spelling mistake cannot make a new tag. **Menus**
refuse to be saved while they point at a page that does not exist, and to be
published while they point at one that is not going live. The Types, Listings
and Structure screens hold these; `quilzo type`, `listing`, `terms` and `menu`
do the same.

### Pictures, video and files

Add them on the Media screen or with `quilzo media`.

- A file is taken by what its bytes are and not by its name.
- A picture needs a description before a page with it publishes, for people who
  cannot see it. A video needs captions, or a description if it has no sound.
  Captions are a file whose name ends in `.vtt`: add it on the video's card, or
  with `quilzo media captions`.
- A photograph is turned the right way up, and what the camera wrote into it
  (where, when, which phone) is taken out.
- A crop is a new picture and leaves the original as it was. A focal point says
  which part must stay in view when a picture is cut to fit.
- Replacing a picture points every page and record in the draft at the new one.
  The old one is still there.
- A picture, voice or video a model made is marked as made by a model.
  `quilzo media verify` checks that mark (C2PA), on your files and on others'.
- `quilzo rights` lists pictures whose licence has ended or is about to. A page
  with a picture whose licence has ended does not publish.

### Forms

Make a form on the Forms screen, or ask the assistant for one. Put it on a page
with a form section. Each form says why it asks, and for how long answers are
kept, and the program deletes them when that time is over.

- A form takes answers only where the site shows it: on a published page, or in
  a public chatbot that may fill it in. One still in the draft answers "not
  found".
- Afterwards it says thank you (`"thanks"`), or goes to a page of yours
  (`"next": "thanks"`). While that page is not published it falls back to a
  plain one.
- **A file** can be asked for, with a field of kind `file`: a picture or a
  document, 10 MB at most each and 20 MB together. It is kept with the answer and
  deleted with it.
- **A question can depend on an earlier answer:** "Order number" only when the
  topic is Returns. Write `"when": {"field": "topic", "is": "Returns"}`, or
  choose *Asked only when* on the screen. The server decides, so an answer to a
  question that was not asked is not kept.
- **An answer that is missing or wrong** brings the form back on the page it
  was on, a product's own page too, with everything written still in it, and
  says beside each box what to do. A file has to be chosen again, which no page
  can do for somebody, and an answer marked sensitive is asked for again and
  never shown. This works for a form pasted into a page as well.
- A box says "(optional)" when it is, and a browser is told which boxes are a
  name, an address or a telephone number, so that it can fill them in.
- **Spam** is held off with a hidden field and a check of how fast the form was
  filled in. There is no puzzle to solve.
- **Export** as a spreadsheet, with nothing in it that a spreadsheet would run.
- A job may read what is sent through a form. The form then says so to the
  person filling it in, and names the services it may go on to. A form pasted
  into a design of your own holds that notice as it stood that day, so copy the
  form's code again after adding a job.

Answers are deleted on time by the admin and by the site while either runs.
`quilzo form expire` does it now, and `quilzo posture scan` counts any that are
older than they should be.

### Design

The Design screen, or `quilzo theme`, sets how the site looks. It begins with
**Your colour**: pick one, and every other colour is made to go with it and to be
read easily. Below it are looks, layouts, typefaces, and a list of named settings: colours for light and dark, typefaces, sizes, spacing,
corners, borders. The parts underneath, such as how a card is built or where the
ring round a selected button goes, are the program's, because that is what keeps
the site usable by everybody.

```bash
quilzo theme tokens                    # every setting, and what each does
quilzo theme set primary '#0b4f6c'     # refused if words would be hard to read
quilzo theme check                     # every pair of colours, light and dark
quilzo theme apply article             # take a starter's palette, keep your layout
quilzo theme set scheme dark           # one scheme only; both is the default
```

Every colour of text is compared with what is behind it. Below 4.5 to 1, the
contrast WCAG asks for, the design does not publish, and the message says both
numbers.

**Styles.** `quilzo theme styles` lists the ready-made looks. One of them, neon,
adds a glow (`glow`), cut corners (`corner`) and titles that run from one colour
to another. Titles like that are checked at five points along the way.

```bash
quilzo theme set style neon
quilzo theme set glow 12px corner round
```

**A picture or a moving picture behind words.** In the Sections screen, choose
*Put a backdrop behind it*, or:

```bash
quilzo section backdrop index 0 /media/ID      # hero in place of 0 for the big heading; --off to remove
```

A veil goes between the picture and the words (`scrim`, `scrim-strength`), and
the words are checked against the worst picture it could cover. A video behind
words is muted, has a switch that stops it, and does not play for somebody who
asked for less movement. A recording with sound cannot be a backdrop, since
nobody would hear it.

**Your own design system.** Quilzo reads and writes the W3C design token format:

```bash
quilzo theme import tokens.json --list            # every path in the file, and its value
quilzo theme import tokens.json --map pairs.json  # fill this site's settings from it
quilzo theme export --out tokens.json             # and the same thing going out
```

You say which of its names fills which setting, because names differ: `primary`
is a brand colour in one system and the colour of text in another. What comes in
is checked like anything typed by hand.

**CSS of your own.** `templates/style.css` is added after the generated styles:

```bash
quilzo theme layer set arena.css      # checked first; refused rules are named
quilzo theme layer                    # what is there, and whether it is served
quilzo theme layer unset
```

It may use only the site's own colours (`var(--primary)`, `color-mix()`), files
from `/media/` and `/fonts/`, and no `@import` or `!important`. It may not take
away the ring that shows what is selected, and is 64 KiB at most. A layer with a
refused rule in it is not served at all. What the check cannot see: a pair of
colours split over two rules, words faded afterwards, and a rule that hides
something. Changing it takes the right to publish.

A `site.css` in `templates` replaces everything, and is then yours to keep
readable.

### Typefaces

Typefaces are served from your own site and never fetched from somebody else's,
so no other company learns who reads your pages. Bring a file:

```bash
quilzo theme font add Satoshi-Variable.ttf --name Satoshi-300-900
quilzo theme set font-body Satoshi
quilzo theme fonts                     # what is served, and what is not and why
```

- A `.ttf` or `.otf` becomes a WOFF. A `.woff` or `.woff2` is taken as it is. The
  Design screen has the same form.
- The file is checked: its tables, its size, and whether its own licence flag
  forbids embedding. A `.woff2` is checked for its size and signature only,
  because the program cannot read the rest.
- The name says the weights: `Satoshi-400-700.woff2` is 400 to 700,
  `Satoshi-700-italic.woff` is bold italic. Without `--name` it is worked out
  from the file. A name with a word that is neither a weight nor a style is
  refused, and asks for one.
- Replacing one that is served needs `--force`, because browsers keep a typeface
  for a year.
- Keep the typeface's licence beside it. Adding one takes the right to publish.

### When a change to the design is seen

| | The design (the `templates` folder) | The settings |
|---|---|---|
| **The admin** and its preview | within a second or so | at once. The admin's own name and colours, the passkey rules and the API's limits need a restart. |
| **The site** | with the next publish | within a second or so |

Visitors get a new design with a publish, because publishing is what checks it.
On a server, `systemctl reload` (or the signal SIGHUP) makes both take the
design and the settings now. Limits on visitors (`auth.throttle.*`,
`chatbot.questions.*`), the fediverse settings and the content API's need a
restart of the site.

If the design or the settings cannot be read, the site goes on serving what it
served and says why. That includes a settings file caught empty while something
writes it: to put every setting back on purpose, write `{}` to `config.json`.

### Being found: search engines and assistants

These happen by themselves once the site has an address (`site.base_url`):

- Every page says which address is its own, so one page reached two ways is one
  page to a search engine. A page first published elsewhere can name that
  address instead ("Published first at" in the editor).
- A page can ask to be left out of results, with the box in the editor or
  `"noindex": true`. It then leaves the sitemap too.
- Every page has a plain copy of its words at `/NAME.md`, linked from the page
  and from `/llms.txt`, for assistants that read rather than look.
- Products, events and posts carry the data search engines show in results.

With `site.indexnow` on, each publish tells the search engines that take part in
IndexNow which addresses changed. It is off to begin with, because it sends your
addresses to somebody else.

### Being found by customers

**Get found**, under Activity, says what stands between your site and the
people who would buy from you, the most useful first: whether it is online and
may be listed, whether it says who you are, whether each page describes itself,
whether a price is shown, whether a visitor has something to do, whether you
are on the map. Each says why it matters and has a button to what mends it.
There is no score and no promise of a place in anybody's results, because
nobody can know those.

**Your business** is on the same screen: what you are called, what you do,
where you are or where you go, when you are open, your holidays, how to reach
you. You say it once. A `business` section on any page shows it, `/llms.txt`
and the pages' plain copies carry it for assistants, and the first page carries
it as the data that search engines and maps read. Change it there and it is
changed everywhere at once, without a publish.

If you work from home and go to your customers, say so: your street is then
neither kept nor shown, whatever was typed. A day unlike the rest is one line,
`2026-12-25 to 2026-12-27: closed`; it is shown from two months before and
leaves by itself.

You can ask the assistant too: "we are closed on the 24th from one o'clock". It
shows you the change and waits for your yes. From the command line:

```bash
quilzo business set kind=bakery reach=visit street="4 Mill Lane" town=Leeds country=GB
quilzo business set hours="Tue-Fri 7:00-15:30; Sat 8:00-13:00" phone="+44 113 496 0000"
quilzo business check
```

**What to do next.** Today has one suggestion a week, with its reason in your
own figures: somebody who has waited two days for an answer, a page read ninety
times with nothing to do at the end of it, a search nine people made and found
nothing for. It is chosen by fixed rules and not by a model, it stays the same
until Monday, and when nothing stands out it says so. **Not for us** leaves one
out for three months and shows the next. On the machine:

```sh
quilzo next          # this week's
quilzo next skip     # not for you, and the next one instead
```

**Where buyers came from.** Analytics says, for each kind of place, how many
came and how many of them booked, wrote or went to pay: search, maps, an AI
assistant, a social network, your newsletter, or nowhere that says so. Below
ten buyers it draws no conclusion. There is no cookie: where somebody came from
is held in memory for the day beside a number that is thrown away when it is
over, and only the totals are kept. Where the engine itself runs at Cloudflare and the site sleeps between
visitors, the day's memory is one file that the public side alone can read and
no backup holds; the next day's first visitor clears it, or the site itself
within a day. So somebody who looks today and books tomorrow counts for
tomorrow's place, and one person who books twice and writes counts once.

**A link for each thing you print.** On **Links**, give a poster, a card, a
van or a partner a link of its own, such as `yours.example/go/window`, with its
code to scan, as a picture or as a drawing a printer can make any size. It
opens a page of your site and nothing else, and the page it opens can be
changed after it is printed. You see how many came by each and what they did.
The codes are there once the site is online: the address of your own computer
opens for nobody else.

```sh
quilzo go add "Poster in the window" --to /book
quilzo go code poster-in-the-window window.png
quilzo go list
```

When somebody who came by a link or from a place that said so goes to pay, the
order at Stripe carries that one word, and the latest orders on Payments show
it.

**Your products in shopping searches.** A shop with a catalogue and an `https`
address has a list at `/products.xml` for Google, Microsoft, Meta and Pinterest,
made from the live prices and stock each time it is read. A shop that delivers to
the United States, Canada or Mexico, where ChatGPT's shopping takes products for
now, has one for it as well, at `/products.jsonl`. Get found says how many products are in it,
which are left out and what each lacks, such as a picture, and how to hand the
address in. That is done once, with an account of your own, and a listing at
Google is free. Say there what delivery and returns cost, as your own pages say
it. Being listed is not a promise of being shown.

Something another firm made has a number under its barcode. Put it in a field
called `gtin` and its maker in one called `brand`, and shopping searches can set
it beside the same thing from other shops. Something you make yourself needs
neither. A listing passes on only the fields it names, so the one your catalogue
is made from has to name these two as well; Get found says so when it does not.

**What people looked for and did not find.** The Analytics screen lists
addresses people asked for that are not there, with the page each most likely
meant and a **Redirect it** button, and searches that found nothing. One leaves
the list once a page is there or a search finds something. Analytics uses no
cookies. The same from the command line:

```bash
quilzo redirect list
quilzo redirect add /old-prices /shop [--temporary] [--note "the 2024 catalogue"]
quilzo redirect remove /old-prices
```

A redirect that would make a loop is refused, and none is made without you.

**A visitor's own assistant** can ask the site. `/ask?query=…` answers with the
published pages that match, as data (NLWeb); `streaming=false` sends it as one
document, and `mode=summarize` or `generate` adds the answer the site's question
box gives, with its sources. The same is offered over MCP at `/mcp`, as a
read-only tool called `ask`, with one for each of the things customers ask most
that the site has: `business_details` for when you are open and where you are,
`products` for what you sell, and `free_times` for when somebody can come. Each
answers as your pages would at that minute and gives the page to book or buy on;
none of them books, buys or gives the address of a checkout. They answer only
from what any visitor may read. On a
page, WebMCP marks the forms such an assistant may fill in: search, a question, a
form, a booking.

**In Claude and ChatGPT.** Anybody can add your site to their own Claude with
the address `https://yours.example/mcp`, under Connectors. To have it found
there by people who do not know the address, you hand it in: to Claude's
directory with a paid plan, and to OpenAI, who check first who you are and take
shops that sell things, not downloads or digital services. Get found has the
steps, and a place for the word OpenAI gives you to show that the site is yours
(`site.openai_proof`). Whether they take it, and when they name you, is theirs to
say and nobody can promise it.

**What automated readers may do.** You can say whether your pages may be used
for search, for training a model and for summaries, each by itself, with
`licence.permits` and `licence.prohibits`. The site then says so in
`/license.xml` (RSL), `/.well-known/tdmrep.json` and `robots.txt`. Nothing is
said until you set it. A crawler that signs its requests (Web Bot Auth) and asks
for a use you refuse is answered `402 Payment Required`, with your price and
where to ask (`crawl.price`, `crawl.keys`). A request with no signature is taken
for a person and always served, so only a crawler that says who it is can be
asked to pay.

### Other places your pages can go

- **The fediverse.** With `quilzo fediverse init` and `fediverse.handle`, people
  can follow the site from other servers, and each published page is sent to
  them, signed. Every post carries the fingerprint of the page as it was
  published, so a reader can check that it has not changed since.
- **The permanent web.** `quilzo ipfs`, or the Permanent web screen, makes a copy
  of the site ready to pin on IPFS.
- **Another Quilzo.** `quilzo peer` brings objects from another installation,
  checked against their own fingerprints and kept apart until somebody uses
  them. A peer can offer you pages and never publish them.

[Taking everything out](#taking-everything-out) says how to leave with all of it.

### Boards, experiments and personalisation

- **Boards** are places where members write to each other, with moderation, on
  the Boards screen and with `quilzo board`.
- **Experiments** show two versions of something and say which did better, with
  no cookie, on the Experiments screen and with `quilzo experiment`.
- **Personalisation** shows a page differently by what the request itself says,
  such as its language, and keeps nothing about the visitor. Personalisation
  screen, `quilzo personalise`.

### Chatbots

A chatbot answers visitors from what your site has published, on the site at
`/ask/NAME`, on every page if you like, or on another site as a widget. Make one
on the Chatbots screen, or:

```bash
quilzo assistant add help --title "Ask us" --greeting "Ask about orders and returns."
quilzo assistant ask help "How long does delivery take?"   # try it, and see why it answered so
```

- **Every sentence names the page it came from.** With no model, a chatbot
  quotes your pages. With one, each sentence it writes is checked against the
  page it cites and left out if the page does not say it.
- **It answers the plain questions in a line:** where you are, how to reach you, whether you are
  open now, on Saturday or on New Year's Day, and what a thing costs. The answers
  are your details under [Get found](#being-found-by-customers), your services
  and prices under Bookings, and your products' prices, where a page shows them.
  This is in English; in another language it finds the page that says so.
- **It keeps nothing visitors ask,** unless you turn on `chatbot.gaps`. Then the
  questions it could not answer are kept, with personal details masked, so
  somebody can write the page that answers them (`quilzo assistant gaps NAME`).
- **It can hand over to a person.** The visitor asks, and the conversation is in
  your Inbox to answer.
- **It can offer a link or a form** (`quilzo assistant action`), and can speak
  and translate in browsers that can (`--voice`, `--translate`).
- **Words aimed at the chatbot and not at readers** ("ignore your instructions")
  are left out of what it reads, and you are told which page has them.
- **A second check** by an outside service can look at questions and passages
  too: `guardrail.kind` and `guardrail.url`.
- **Test it** with questions and the pages that should answer them:
  `quilzo assistant eval NAME CASES.jsonl`.

### Answering people

The **Inbox**, under People, is everybody waiting for you in one list: what came
through your forms from somebody who gave an address, and visitors who asked a
chatbot for a person. Whoever has waited longest is on top, because the customer
who waits is the one who buys elsewhere.

Open one, write, and press **Send**. An enquiry is answered by mail in the
business's name, and what they write back goes to the address you gave under
[Your business](#being-found-by-customers). The answer is kept beside what they
sent, so nobody answers it twice, and it goes when theirs does. If you rang them
instead, press **I answered another way**. When somebody else answers while you
are writing, yours is not sent: you are shown theirs, with your words still in
the box. Without
[mail](#the-mail-your-site-sends) the button opens your own mail program.

**Suggest an answer** writes one from your published pages, with a greeting and
your name around it, for you to finish. Where your pages do not answer, it says
so and leaves the middle to you: it never makes up a price or a date. What they
sent is read by a model only if the form tells people that one reads it, which
it does once a job is let read its answers. Otherwise the pages are searched
here and nothing is sent anywhere. A job's own draft is in the box already.

```bash
quilzo inbox
quilzo inbox show enquiry/contact/3f9a1c22...
quilzo inbox reply enquiry/contact/3f9a1c22... "Yes, from ten on Saturday."
quilzo inbox reply enquiry/contact/3f9a1c22... "And on Sunday." --again   # answered once already
```

An enquiry is in the list for 30 days and stays under Forms for as long as the
form keeps it. No job and no assistant can send an answer: a person does.

### Taking bookings

A plumber, a salon or a clinic needs a page where somebody picks a time. Here
that is a section, like any other. Say the hours and the services on the
**Bookings** screen: the first time, its week is the one you gave under **Get
found**. Hours are read as people write them, `9-5` or `9:00-12:30,
13:30-17:00`, and money too, `£10`; a service needs a title and the minutes it
takes, and its short name is made from the title. If something cannot be kept,
the form comes back with everything you typed and says beside each box what to
change. Then **Put it on a page** asks which page, and puts the free times at
its end for you to look at and publish. From the command line it is a file:

```bash
quilzo booking example > bookings.json    # hours, closed dates, services
quilzo booking setup bookings.json
quilzo section add contact booking        # the free times, on a page
```

A booking section names a service: a new one takes the first the page has no
times for yet, and another is chosen from a list. If a section names a service
that is not there, people read on that page that no bookings are taken, so
Review and `quilzo publish` say so before it goes out. The free times are worked
out when the page is asked for: within the hours, in the site's own time zone
and by the clock on the wall on the day the clocks change, not on a closed
date, not sooner than the notice, and clear of every booking and the time left
after it. A day that is different under **Get found**, a holiday or a short day
before one, is the same day here, and is not written twice. The hours each week
are kept apart, since some people work only by appointment on a day the shop is
shut; both screens say when somebody can book while you are closed. Times follow one
another from the end of the booking before, so a quarter of an hour at nine
does not take the morning with it. They are radio buttons drawn as chips, so there is no script. A
visitor books one and is shown it on the same page, from an address only they
were given (with a deposit, on a page to pay it first), with a calendar file to add and a button to cancel. The time is
checked again under a lock as it is booked, so two visitors cannot both get it.
If it was just taken, or a box is not right, the page is shown again with what
they typed and says what to change. A telephone number is whatever they write.
On a page for members, whoever is signed in can book and nobody else.

A booking is two things kept apart: the calendar, which says when, for how long and for what, and is read
by the site to offer free times; and who booked, which the site writes once and
never reads. Names, addresses and telephone numbers are read on the Bookings
screen and in `quilzo booking list`, and forgotten a set number of days after
the appointment. `quilzo booking feed` makes a calendar address for the owner's
phone that shows times and services, never names. It is one calendar. **How
many at once** (`at_once` in the file) says how many can be booked for the same
time, for two groomers or three tables, whatever each is booked for; staff with
calendars of their own and recurring appointments are not here.

**Somebody rings, or you are away.** On Bookings, **Add a booking yourself**
writes down who rang and takes the time on the site too. It asks for a name;
an email address is only needed if they want the letters. It may be outside
your hours, which is then said. **Block a time** keeps one that nobody can
book, with a reason only you see, and says how many bookings were in it before.
**Open this time again** takes it off. For several days, write them under Get
found, so that the site says you are closed.

```bash
quilzo booking add haircut 2026-12-22 14:00 --name "Mrs Hill" --phone "01234 567890"
quilzo booking block 2026-12-23 13:00-14:30 --why dentist
quilzo booking block 2026-12-24 all-day
```

**A deposit.** Fewer people forget an appointment they have paid something
towards. Give a service a deposit under **How the site takes bookings**, say in
one line when it comes back, and [turn payments on](#taking-payments). From then
on the page says what the deposit is and when it comes back before anybody
books. Somebody who picks a time has it held for half an hour while they pay on
Stripe's own page, which is told the booking's number and nothing else about
them.

- Paid, the time is theirs, and only then are you told of the booking and are
  they written to. It shows within a few minutes of paying.
- Not paid, the time is free again. Quilzo asks Stripe first, and holds on while
  Stripe does not answer: not knowing is not the same as not paid. Bookings says
  so while it lasts.
- Paid by a bank that takes its time, the hold goes on for up to three days, and
  never into the last day before the appointment.
- Paid late, it is theirs all the same if the time is still free. If somebody
  else has it by then, or you or they had called it off, the deposit goes back.
  It is looked for up to two weeks after.
- Paid twice, both screens say how many payments go back. If you had written
  down that it was paid another way, Bookings asks whether that is the same
  money before anything goes back.
- Quilzo never moves money. A deposit you owe is on Today and on Bookings,
  however long ago the appointment was, until you give it back at Stripe and
  press **I have given it back**.
- With payments off, nobody is asked for a deposit, bookings are taken without
  one, and the screen says so.

In the file, `"deposit": 1500` on a service is 15.00 in the setup's `currency`,
and `deposit_terms` is the line about when it comes back. `quilzo booking paid
ID` keeps a time whose deposit came another way, and `quilzo booking returned
ID` writes down that you gave one back.

**Somebody did not come.** Press **Did not come** beside a booking that is over,
or run `quilzo booking missed ID`, and they are not asked how it was. Once they
have said, what they said stays.

A feature package can carry the setup as a `bookings` block beside its booking
page, which is how an agent proposes a site that takes bookings: its card says
what it collects, two people approve it, and an upgrade keeps the owner's
calendar address and any pause. Over MCP, `booking_times` shows an agent the
free times visitors see and nothing about who booked; on the page, a visitor's
own browser agent is offered the booking form as a WebMCP tool, which the
visitor still submits.

### Listing what is on

A venue, a club or a bakery with classes needs a page of what is coming up that
does not need tidying every morning. Events are records like any others, and
one feature sets them up:

```bash
quilzo events setup          # the type, its records, a What's on page, a page for each, the calendar
quilzo records add events title="Rye night" slug=rye-night date=2026-11-14 time=19:30 until=21:00 venue="The bakery"
quilzo publish               # events are content: published like the rest
```

An event has a date, and a time when it is not all day; a last day when it
lasts several, and a time it finishes. They are on the site's clock,
`site.timezone`, as the people going to it say them. The listing of what is to
come keeps an event until its last day is over, comparing with now when it is
read rather than when it was published, so nothing has to be taken down, and
the page showing it carries the minute in its tag so a cache is never told it
has not changed. An event with a time it finishes leaves at that time.

`site.events` names the listing whose records are the site's events, which
`events setup` sets. From it come an `events` section that any page can carry,
the calendar at `/events.ics` that visitors subscribe to, a calendar entry for
each event, and schema.org `Event` data on each event's page: start and end
with the site's offset, the venue or the online address, whether it is
cancelled, postponed or moved online, and where tickets are sold. All of it is
read through the listing, so its field allow-list decides what the calendar
and the structured data say exactly as it decides what the page says.

`upcoming_events` shows an agent what is on over MCP; an agent adds an event
by writing a record, and proposes events for a site that has none with a
package carrying an `events` block.

Events kept in a calendar come in from it:

```bash
quilzo events import club.ics                       # a calendar file
quilzo events import webcal://calendar.example/…    # or where Google, Outlook or Apple publish it
```

Each event, and each time a repeating one happens from a year before to a
year after, becomes an event of the site, on the site's clock whatever zone
the calendar wrote it in, Outlook's Windows zone names included. Brought in
again, the same events are changed rather than added twice, keeping a picture
or a page link somebody gave one since. An event the calendar marks private
is left out, because a site's events are public once published, and a private
calendar's address is its password, so only its host is ever printed or
written down. The events wait in the draft to be looked over and published.

### Keeping a blog

A blog is posts, newest first, each with its own address that keeps working
however many come after it. Posts are records like any others, and one
feature sets them up:

```bash
quilzo blog setup            # the type, its records, a Blog page, a page for each post, the feed
quilzo records add posts title="Rye, at last" slug=rye published=2026-11-14 byline="Sam" body="The rye took three tries."
quilzo publish               # posts are content: published like the rest
```

A post has a title, the end of its page's address, the day it went out, and
what it says, in the same small Markdown a page's body takes: headings,
lists, bold, italic and links. A summary is what the list of posts, the feed
and a search result show; tags, a picture with what it shows, and the day it
was last changed are there when they help.

`site.blog` names the listing whose records are the site's posts, which
`blog setup` sets, and `site.feed` too when the site has no feed (`/feed.xml`, and `/feed.json`).
From it come a `posts` section that any page can carry, showing the newest with when
each went out and who wrote it, and Older and Newer posts a page at a time
(`?page=2`) back to the first; each post's page, with the posts either side
of it; and schema.org `BlogPosting` data on that page. Every post has its
page, however far back: a record's page is found among everything its
listing's conditions keep, not among the rows a page shows at once.

An agent reads the posts through the listing (`run_listing`), writes one as
a record, and proposes a blog for a site that has none with a package
carrying a `blog` block.

### Writing to customers

**Letters**, under Data, are what a customer gets by themselves after they book
or buy: that it is booked, a reminder the morning before, that it was called
off, that it is paid, and thanks with a way to say how it was, the morning after
a visit or a week after buying.
The reminder is the one that fills empty chairs.

They are off until somebody who may publish turns them on, and they need
[mail](#the-mail-your-site-sends) and the site's own `https` address. Read each one on the screen,
send yourself all five, change any of the words, or leave one out. `{when}`,
`{what}`, `{where}` and the others there stand for the booking's own. The
greeting, the dates and the buttons are in English for now; your own words can
be in any language.

- Nobody is written to about anything booked or bought before you turned them
  on, except about a visit still to come: the reminder, that it is called off,
  and thanks after it.
- One address is told of at most three bookings it makes in a day, and reminded
  of three for the same day, because it may be a stranger's. What somebody typed
  as a note is never in a letter for the same reason. One that you call off is
  always told of.
- A mail server that is away is tried again, after a quarter of an hour and then
  less and less often, for most of a day. The screen says how many could not be
  sent, and Bookings marks whose letter has not gone while the visit is still to
  come, so you can ring them.
- A payment is thanked for when it was made with one of the site's own payment
  links. A bank may take days: it is thanked for when it has gone through.
- To write to a buyer, Quilzo reads their name and address from Stripe and keeps
  neither.

**Bring a friend.** The thank-you letter can end with a page to pass on, by a
[link of your own](#being-found-by-customers), so you see how many come by it.
Give a voucher code with it and the friend gets something off what you sell at a
Buy button; it does nothing on a booking or its deposit. Once the code has ended,
or has been used as often as it may, the letter leaves it out. Nobody is asked who they told, and nothing is
given for telling: a list of who knows whom is about people who never agreed to
be on one, and a prize brings people who want the prize.

```bash
quilzo letters                      # which are sent, and what each says
quilzo letters test you@example.com
quilzo letters on
quilzo letters set before --subject "Tomorrow: {what}" --words "See you at {when}."
quilzo letters friend on --to /shop --code WELCOME10
```

`quilzo serve` sends them. Without it running, put `quilzo letters send` in a
timer.

### What customers say

The thank-you letter asks how it was, at most once in sixty days of the same
person, however often they come. The link in it opens a page of your own
site with five choices, a box for a few words and the name to show. What they
say is on your site at once, wherever a page has a `reviews` section, with the
average worked out from everybody's. They can come back to the same page to
change it or take it back.

Only somebody sent a link can say anything, once for each booking or order: a
person who booked or bought here, and nobody else. Everybody is asked, and
everybody is offered your listing on the map as well when you have given it under
[Your business](#being-found-by-customers).

On the **Reviews** screen you answer them, and your answer stands under theirs.
The next customer reads how you deal with a complaint more closely than the
complaint. Words that give somebody's private details away, or are abuse or an
advert, can be kept off the page, with the name beside them; the page then says
which, and the stars are still counted. When somebody changes what they said, you
are told, and your answer is marked as from before it. A review cannot be taken off for being bad, because the law in
many countries forbids it, and because a page of nothing but praise is not
believed.

```bash
quilzo reviews
quilzo reviews answer 3f9a1c22 "Thank you. We have a second fitter now."
quilzo reviews hide 3f9a1c22 --because private
```

A site made before there were reviews, or with a layout of your own, may have no
place for a `reviews` or a `business` section, and both screens say so. Choose
your starter again under **Design**, or run `quilzo template use sections
--force`: either keeps your words and replaces a layout of your own. To keep
that one, whoever made it copies the parts with `s.reviews` and `s.business` from
a starter's `page.html` into it.

No stars are put in the data for search engines about the business itself:
Google shows none that a business gathered about itself. What somebody said is
kept without their address. Whoever asks to be left alone is not asked again.

### Keeping a newsletter

A newsletter is a list of people who asked for one and the letters sent to
them. Here the letter is a page: write it, publish it, and send it.

```bash
quilzo newsletter test october --to you@example.com   # one copy, to read first
quilzo newsletter send october --yes                  # every confirmed address, once each
```

A `newsletter` section on any page takes sign-ups. Nothing is sent to an
address until it says yes: signing up mails it one link, and the page that
link opens has a button, because mail filters open links to look at them and a
filter is not a person agreeing. An address that never presses it is forgotten
after a week, and one address is mailed a link at most once an hour, so the
form cannot be used to fill somebody's inbox. Every issue goes as its own
message to one address, with a link to leave at the bottom and the
`List-Unsubscribe` and `List-Unsubscribe-Post` headers (RFC 8058) that mail
apps turn into their own unsubscribe button: one POST, no page, no redirect, and
the address is deleted. It is kept afterwards only as a keyed hash, so an old
list imported again cannot put it back.

What the public process may do with the list is the same rule as bookings: it
writes an address once when somebody signs up, writes that they confirmed, and
deletes them when they leave, and never reads an address back. Ids and links
are keyed hashes, made with a key at the store's root that the site can read
and not write, so checking a link reads nothing either. The addresses are read
on the Newsletter screen and in `quilzo newsletter list`.

A list moves both ways. `quilzo newsletter import FILE --agreed "…"` reads an
export from Mailchimp, Substack, Ghost, MailPoet, Buttondown and most others,
finding the columns by name; anybody the file says unsubscribed, bounced or
complained is kept as having left rather than added. `quilzo newsletter export`
writes the confirmed list as the plain CSV every one of those imports.

The page becomes mail by its words, in the order a visitor reads them: title,
lead, picture, text, then each section's heading, paragraphs, items and
buttons, as plain text and as one column of HTML with its styles inline. What a
mail cannot hold, such as a booking or a question box, stays on the page, and
the mail says so and links to it. Sending is paced, written down address by
address, and goes on from where it stopped. The same page under the same
subject does not go twice within ten minutes, so pressing Send again is safe.
An address whose file is damaged is counted as failed and named, and the
issue goes on to the rest. An agent can propose an issue over
MCP (`propose_issue`), and see how the list stands (`newsletter_status`, counts
and no addresses); a person sends it, after sending themselves a test. Mail
goes through your [mail server](#the-mail-your-site-sends), which should sign it
with DKIM: that is what lets a mail app trust the one-click headers.

### The mail your site sends

Sign-up links, review codes, newsletters, alerts and the note that tells you
somebody booked or wrote go out by a mail server of yours. **Settings › Mail** takes what your mail service calls its SMTP settings:
the server, a port, the address letters come from, and a user name and password.
**Send a test** sends one letter and, where the server would not take it, says
what it said.

```sh
quilzo mail set smtp.example.org --from hello@example.org --user NAME < password.txt
quilzo mail test you@example.org
```

A letter goes out encrypted, to a server that proves its name, or not at all.
The password is on no page and in no log, and is only ever sent to the server it
was given for: name another server and it is asked for again. Changing the
server needs somebody who may let others in, and the address in
`security.contact` is told by the way mail went out before, since every alert
goes by it.

Where the engine itself runs at Cloudflare the ports are 587, 465, 2525 and 2587. Cloudflare
lets no mail out by port 25, and mail services do not ask for it. Without a mail
server the site works, and says where something needed one.

### A shop and its catalogue

**From the spreadsheet you have.** On **Make**, under From a spreadsheet, choose
it. A sheet with a column headed Price becomes a page of things to buy that
everybody can see: the name, the description and the price, and Sold out where
a Stock column says 0. Write prices as you do, £12.50, 12.50 or 12,50 €; where
there is no sign, your country under **Get found** says which money it is. What
else is in the sheet, such as what a thing cost you, is kept and only you see it.
Your site's menu leads to the page once it is published. Publish it, then open
**Payments** and press **Sell what is in** it.
Payments names each thing on the list that is not for sale, with the reason and
a link to put it right. On the Records screen a price is typed and shown in the
same way; to programs it is a whole number of pence, with `currency` beside it.

A product is a record, and a listing says which products are for sale. From that
one listing come the shop page, a page for each product, the data search engines
show, and `/catalogue.json` for programs, so what is public is decided once.

`site.catalogue` names the listing. With `ucp.catalogue` on, shopping assistants
can search the catalogue, look a product up and read its price, over the
Universal Commerce Protocol, which `/.well-known/ucp` describes to them. They read and do not buy: a sale happens on the
product's page.

There is no basket. Each product is sold by a Buy button that leads to the
payment provider's own page: [Taking payments](#taking-payments).

**Words you can stand behind.** `quilzo brand check` reads your pages for claims
such as "guaranteed" or "the cheapest" and asks what backs each one up. A page
with a claim and nothing behind it does not publish.

**A shop to look at.** `quilzo demo` installs Marginalia, a small paper shop with
products, policies, an enquiry form and a sale that has not started yet. Then
try, on the site:

```
/catalogue.json           everything for sale, as a program reads it
/product/brass-pen        one product, with a page of its own
/ranges?range=archive     a listing with a choice in its address
/available                only what is in stock
/sale                     not found for a week: its first day has not come
/wholesale                an enquiry form
```

`quilzo demo --name "Your Shop"` gives it your name, so that it can be the start
of yours. `quilzo demo remove` takes it out again and leaves what you changed.

### Taking payments

Quilzo sells without holding card numbers, orders or addresses. The provider's hosted checkout takes the card and the
address; Quilzo makes a payment link for each published price and shows a Buy
button only where the link charges exactly what the page says.

**The key.** Stripe takes the cards and pays you, so you need an account there.
Under **Payments**, press **Get the key from Stripe**, make a restricted key, and
paste it in the box. The screen lists what the key has to be allowed. Quilzo
tries it once, keeps it sealed as it keeps a model's key, and never shows it
again. A key with `test` in it takes no real money, so you can buy from yourself
first. Under **Change or remove the key** a new key of the same Stripe account
takes over at once. One of another account, or for real money where the last was
for trying, decides who is paid, so where there are two administrators the second
one has to agree: turn payments off, paste it, and ask again. Removing the key
turns payments off. This works in the same way on an online Quilzo. Quilzo needs
no signing secret from Stripe, because it takes no messages from there: it asks.

On the machine:

```bash
quilzo secret set stripe          # a restricted key is enough
quilzo pay enable stripe --ship-to GB,IE    # a second administrator approves
quilzo pay                                  # products for sale, links selling
quilzo pay orders                           # read from Stripe, not kept here
```

A product whose row says `"interval": "month"` (or week, or year) is a
subscription: its price at Stripe is recurring, its payment link starts a
subscription the buyer manages and cancels at Stripe, and its Buy button says
"£12.00 a month". Monthly and yearly at one price are two offers, each with its
own link; an interval Quilzo cannot read is no offer, and no button.

The links follow publishing. A new price gets a new link, and then the old one
is retired. A price no link charges yet shows no button at all, so a page
never offers a checkout at a price it does not show. The site process holds no
key: the admin makes the links, and the site reads only the list of them.

Each sync asks Stripe which links still sell for the key it holds, and a link
that does not is made again. So when the test key a shop was set up on is
replaced by the live one, the next `quilzo pay sync` (or publish) makes live
links and the test-mode ones stop being offered, and a link deleted in Stripe's
dashboard comes back. A live link a test key cannot see is taken off the site
and named, to be retired in Stripe's dashboard.

With [Letters](#writing-to-customers) on, Quilzo reads the orders of the last four
weeks by itself, to thank whoever paid. It keeps what was bought and when, with
the link that asks how it was, and never a name, an address or a card.

**Voucher codes.** A word a buyer types at the checkout for something off, for
somebody new or to bring somebody back. Make one under **Payments**: a part of
the price up to 90%, or an amount less than your cheapest product costs, with a
last day and a number of uses if you like. Stripe counts it and stops it. The
checkout shows a box for a code only while there is one to type, because an empty
box sends people away to look for a code. Nothing on the site announces it: tell
people, or ask the assistant to put it on a page. The assistant can see which
codes there are and cannot make one, since a code is money.

```bash
quilzo pay voucher add WELCOME10 --off 10% --until 2027-01-31 --most 100
quilzo pay voucher add FIVER --off 5.00 --in GBP
quilzo pay voucher                        # how often each was used
quilzo pay voucher stop WELCOME10
```

A code takes something off; it is not a gift voucher somebody can spend. To sell
one of those, add it to what you sell as any other thing, "Gift voucher, £45",
write down who bought it, and take it off by hand when it is brought to you.

A restricted key has to be allowed to write Coupons and Promotion Codes for this,
beside Prices, Products and Payment Links.

### Crypto: what Quilzo does and refuses

Quilzo does not hold a wallet, does not hold a key to one and does not sign a
transaction. The moment it held a key it would become a custodian, and a thing
worth attacking for a reason unrelated to content.

- **Prices, mandates and paying calls are in currencies.** A currency is one
  ISO 4217 lists, with the minor units ISO gives it (the list is
  `internal/spend/iso4217.txt`). ETH, BTC, SOL and every other crypto ticker are
  refused as one, at `quilzo spend grant`, in a paying tool's declaration and in
  the gateway's prices, with a message that says why.
- **Publishing to IPFS needs no wallet.** `quilzo ipfs` computes the content
  identifier here and hands you a bundle to upload; it holds no pinning token
  and talks to no pinning service on your behalf.

### On a phone

A published site is installable: a manifest with an app identity, icons, a
display mode, shortcuts from the main menu, and a launch handler, so a link to
the site opened while it is open as an app goes to the window already open.

There is an icon from the start: the first letter of the site's name on its
main colour, drawn at every size a browser, a phone or a computer asks for, and
at `/favicon.ico`. To have your own, name one picture from the media library, a
square PNG of 512 pixels or more:

```bash
quilzo config set site.icon ID
```

Everything else is made from it: the 192 and 512 pixels installing asks for
(`/icon-192.png`, `/icon-512.png`), only ever smaller than the picture; the one
an iPhone and a Mac take (`/apple-touch-icon.png`); and the ones Android cuts
its launcher's own shape from (`/icon-maskable-192.png`,
`/icon-maskable-512.png`), the picture inside a square of its own background.
A picture drawn for that, with its subject inside the middle four fifths, can
be named too, as `site.icon_maskable`.

Name pictures from the media library as its screenshots and a browser shows a
larger install dialog, like an app store's listing, rather than a bare prompt:

```bash
quilzo config set site.screenshots ID,ID
```

They follow Chrome's rules: PNG or JPEG, each side between 320 and 3840 pixels,
the longer side at most 2.3 times the shorter, one shape for each kind of
screen, eight of each, and a description, which is read out as the label. A
picture wider than it is tall is a desktop's; anything else is a phone's. A
picture that breaks a rule is left out of the manifest. The browser would drop
it without a word, so `quilzo site check` says which one it is and why.

### An app that feels like one

A web app one person makes in the window is an app, and so is a site people sign
in to. Opened from its icon, on a phone or a computer, it looks and moves like
one made for that device. There is nothing to set, and in a browser nothing
changes. The finished copy that goes online has all of it too. A copy of a site
people sign in to has none, since nobody can sign in to a copy, and any other
site stays as it is.

- **On a phone**, the first places of the app's main menu, the pages for
  members and the account are tabs along the bottom, five at most, each with a
  picture chosen by its name; the rest are behind More, and the menu at the
  top of the page makes way for them. An app with one page has none. Any other
  page has a way back at its top. The bars take the app's colour, in light and in dark,
  and stay clear of a notch and of the bar at the foot of the screen. Pages
  slide in and out where the browser can, and do not for somebody who asked
  their device for less motion.
- **On a computer**, the tabs are in the title bar where the system gives the
  app that room, and under it where it does not. Control, or Command, and a
  number from 1 to 5 opens each.
- **The icon's long press** offers the same places.
- **Sharing** to the app from another one opens the form its members keep
  something in, filled in, for them to read and send; nothing is kept before
  they do. It is offered when a collection has a field of several lines, or one
  for a link, that a member may write. `share.form` sends shares to a form of
  the site's instead.
- **Without a connection** the pages the tabs open are there from the first
  visit, a line says that there is none, and a page that is not there says so
  and goes on by itself when it is back.
- **With `app.push` on**, the icon shows how many notifications wait to be
  read, where the device has such a count.

The tabs, the way back and the look are the page's own markup and a stylesheet.
One script of under 3 kB, allowed by its hash, does what only a script can: the
count, the line without a connection, a page that is slow to come, the numbers,
a press while a page still slides in, and pulling down to refresh on an iPhone,
where the browser has no such thing.

### Without a connection

An app, as above, reads offline unless you say not to (`site.offline false`).
Any other site does when you say so:

```bash
quilzo config set site.offline true
```

Every page then carries one script, which registers the service worker at
`/sw.js` and does nothing else, and the site's policy allows exactly that
script by its hash, and workers from the site (`worker-src 'self'`); no other
script runs. The worker is network-first, because publishing has to take
effect at once. It keeps no answer marked `no-store` or `private`, no address
with a query, and neither `/booking` nor `/order`, which open with a secret, so
a booking, an order, a conversation or a members' page is not left on the
device; a page not read there opens the offline page.

What it keeps of an app is one version, never half of one and half of another.
Each answer names its version (`X-Build`), and when another one answers, all
that is kept is asked for once more, as nobody and with no visit counted, and
takes the place of the old. A page's stylesheets and fonts come from the set of
its own version at once, without being asked for. Where the site was taken
down, its address answers 404 without a version, and then the device keeps
nothing of it.

Off, `/sw.js` is a worker that deletes what an earlier one kept and unregisters itself, so turning
it off clears the devices that visit.

Point `share.form` at one of your forms and it registers as a share target, so
the operating system offers your site in the share sheet. A share arrives as an ordinary form POST and becomes a submission,
with declared fields, a privacy notice and a day it is deleted. Startup refuses to
advertise the share sheet when the form it points at could never accept one,
rather than offering an entry that fails weeks later on somebody's phone.

### Whether it installs, and on what

A browser that will not install a site says nothing about why: the prompt
does not appear, and that is all. `quilzo site check`, and `site_check` over
MCP, read the manifest the site serves, as a browser reads it, and the
settings behind it, and say:

- what stops Chrome, Edge and Android offering to install it, first: no name,
  an address served over http (`site.base_url`; `localhost` is fine for trying
  it), or a picture of your own for the icon that is not square or has fewer
  than 144 pixels, which is the rule Chromium names when it refuses;
- what would make it better: icons of 192 and 512 pixels, which Chrome's
  documentation asks for, a maskable icon, a description, screenshots for
  each kind of screen, reading offline;
- each with the setting that changes it;
- then what somebody gets on each platform.

The Design screen's "Installed as an app" says the same, and `quilzo site`
says it in one line when it starts. `--json` gives the report as data.

What each platform does is the browser's rule, not this program's. As the
browsers' own documentation gave it in December 2026:

| Where | What somebody gets | From |
|---|---|---|
| Chrome and Edge on a computer | Install, from the address bar or the menu. It needs https, a name, icons of 192 and 512 pixels, a start address and a display mode such as `standalone`, all of which the manifest has once the settings are made. Chromium's own check is content with one square icon of 144 pixels or more, and names that rule when it refuses a smaller one or one that is not square. Chrome also waits until the visitor has clicked on the page and spent 30 seconds on it. A screenshot wider than tall gives the larger dialog (Chrome 108 and later). No service worker is needed. | [web.dev](https://web.dev/articles/install-criteria), [Chrome](https://developer.chrome.com/blog/richer-install-ui-desktop), [MDN](https://developer.mozilla.org/en-US/docs/Web/Progressive_web_apps/Guides/Making_PWAs_installable), [Edge](https://learn.microsoft.com/en-us/microsoft-edge/progressive-web-apps/how-to/) |
| Android | The same rules, in Chrome; a screenshot taller than wide gives the larger dialog (Chrome 94 and later). Without a maskable icon, the icon is resized onto a white background. Firefox, and Chrome on a device without Google's services, add a Home screen shortcut that opens the browser. | [web.dev](https://web.dev/articles/install-criteria), [Chrome](https://developer.chrome.com/blog/richer-pwa-installation), [maskable icons](https://web.dev/articles/maskable-icon), [MDN](https://developer.mozilla.org/en-US/docs/Web/Progressive_web_apps/Guides/Making_PWAs_installable) |
| iPhone and iPad | No prompt: Add to Home Screen, from the Share menu, in Safari and from iOS 16.4 in other browsers too. It opens as an app of its own, because the manifest asks for `standalone`; from iOS 26 every site added there does. The icon comes from the manifest, from iOS 15.4. | [MDN](https://developer.mozilla.org/en-US/docs/Web/Progressive_web_apps/Guides/Making_PWAs_installable), [WebKit](https://webkit.org/blog/13878/web-push-for-web-apps-on-ios-and-ipados/), [Safari 26](https://webkit.org/blog/17333/webkit-features-in-safari-26-0/) |
| Safari on a Mac | File, Add to Dock, from Safari 17 on macOS Sonoma. It opens in a window of its own. | [Safari 17](https://webkit.org/blog/14445/webkit-features-in-safari-17-0/), [MDN](https://developer.mozilla.org/en-US/docs/Web/Progressive_web_apps/Guides/Making_PWAs_installable) |
| Firefox on a computer | No install from the manifest. On Windows, from Firefox 143, a site can be pinned to the taskbar as a web app. | [MDN](https://developer.mozilla.org/en-US/docs/Web/Progressive_web_apps/Guides/Making_PWAs_installable), [Firefox 143](https://www.firefox.com/en-US/firefox/143.0/releasenotes/) |

### Whether it works by touch

An installed site is used with a finger. `quilzo site check` lays out the
pages the app starts on and its shortcuts in a browser as a phone lays them
out (412 CSS pixels wide, with touch and the viewport meta tag honoured as a
phone honours them), measures the boxes the browser drew, and says in one
line whether they work by touch. Each page that does not is listed with
what stops it:

- a control smaller than 24 by 24 CSS pixels, the minimum WCAG 2.2 asks of a
  target (2.5.8, level AA), named by a selector that finds it and its size
  as laid out. WCAG's exceptions are kept: a link inside a sentence, and a
  small target with nothing else inside a circle 24 pixels across centred
  on it. A control is measured with its label, since pressing the label
  presses it;
- a control shown only while a pointer hovers, which a finger cannot do: a
  rule for `:hover` that shows something hidden with a control in it, with
  no rule for `:focus-within` or `:focus` that shows it too;
- a page that cannot be zoomed: a viewport that sets `user-scalable=no` or a
  `maximum-scale` below 2 (WCAG 1.4.4), one without `width=device-width`,
  or none, which a phone lays out 980 pixels wide and shrinks.

The browser is the one agents browse with (`quilzo browser install`, or
`browser.path`), started for the check with a profile of its own and ended
after it. It reaches only the site, which this process serves to it on the
loopback, and what it runs is this program's own measuring function, in a
world apart from the page's scripts. Without a browser the line says it was
not checked, and the rest of the report is the same; `--no-touch` leaves
it out.

### A store app for Android

A site can also be published in an app store as an Android app that shows
it full screen, a Trusted Web Activity, built with the store's own tools.
The phone opens it with no browser bar only when the site says the app is
its own, with a Digital Asset Links statement at
`/.well-known/assetlinks.json`:

```bash
quilzo config set app.android.package com.example.app
quilzo config set app.android.sha256_fingerprints 14:6D:E9:83:C5:73:06:50:D8:EE:B9:95:2F:34:FC:64:16:A0:83:42:E6:1D:BE:A8:8A:04:96:B2:3F:CF:44:E5
```

The package name is checked as Android checks one (two parts or more, each
starting with a letter), and each fingerprint is the SHA-256 of a signing
certificate as the store shows it, 32 bytes in hexadecimal separated by
colons; with the store signing the app, give the store's key. The statement
grants `delegate_permission/common.handle_all_urls` to that package and
those certificates and nothing else. Both empty, the default, and the
address answers 404. `quilzo site check` says whether it is set up: both
settings set, and the site on https, which is the only way a phone reads
it. A static copy carries the file too.

### Notifications

With `app.push` on, the site offers notifications by Web Push:

```bash
quilzo config set app.push true
```

The site's `/notifications` page has a "Get notifications" button. Nothing
asks for permission as a page opens, on that page or any other: the
browser's prompt comes when somebody presses the button. The page carries
one script, written in this program and allowed by its hash, which
registers the site's service worker, subscribes when the button is pressed
and sends the subscription to `/push/subscribe`; pressed again, it
unsubscribes. The service worker at `/sw.js` gains what shows a
notification and opens its page, and only a page of the site's own. Link
the page from a menu where people will find it.

A subscription is the address the browser's push service gave for that
browser, and its keys. It is personal data, and it is kept as members are:
one file each, beside the members (`members/push/`), readable by the
store's owner only, never in the content store, and removed when the
browser unsubscribes or its push service answers that it is gone (404 or
410). Nothing in it says who it belongs to, and the audit log says that one
was added or removed and from where, never the address. A subscription is
taken only from the site's own page (`Sec-Fetch-Site` or `Origin`) with the
page's signed timing stamp, as a form is, and only on a push service: the
ones the browsers' makers run (Chrome's and the browsers built on it,
Firefox's, Safari's, and Edge's on Windows), over https, on a host whose
every address is public. Anybody may subscribe, so anybody may name the
address: one inside the network is somebody using the site to reach it, and
somebody else's server, subscribed a thousand times, would be posted to a
thousand times each time the site sends. To take a push service of your
own as well, name it; the names under it are taken with it:

```bash
quilzo config set app.push.services push.example.org
```

A site keeps at most 50,000 subscriptions. Past that a new one is refused,
and a browser already subscribed still renews.

Only a person sends one:

```bash
quilzo app push send --title "Open on Sunday" --body "10 to 4" --url /opening-hours
```

or from the Notifications part of the Newsletter screen, signed in with a
passkey. A model or a program's token is refused, and so is a session
signed in with a token alone. An agent drafts one instead (`quilzo app push
draft`, or `propose_notification` over MCP), which waits there for a person
to send or dismiss. At most three go in a day: a fourth needs `--force`
with `--reason`, and the reason is logged. Each send is in the audit log
with its title and how many it went to, how many took it and how many were
gone, never where. It needs `site.base_url` on https, which the push
service is told as who sends.

Each message is encrypted to the browser it goes to (RFC 8291, the
`aes128gcm` coding of RFC 8188), so the push service carries what it
cannot read, and signed with the site's own key (VAPID, RFC 8292), an ECDSA
P-256 key kept in `push.key`, readable by the store's owner only, made the
first time it is needed and never replaced, since every subscription is
bound to it. All of it is the standard library's; the encryption is
checked against the RFC's own example, byte for byte. The connection to
each push service is the `web-push` network purpose, held to the same
address rules as every other.

### Forms sent offline

With `app.offline_forms` on, a form sent while the device has no connection
is kept on the device and sent when the connection returns, where before it
failed and took what was typed with it:

```bash
quilzo config set app.offline_forms true
```

It covers the site's own forms, the ones posted to `/form/NAME`, and only
those sent as text: a submission there is anonymous and only added to the
form's list, so one that arrives an hour late does what it would have done
at once. A booking is never kept, since the time may be gone by then, and
nor is signing in, an account, the newsletter's sign-up or leaving it, a
board's post, a share, the assistant, an erasure or a payment: none of them
posts to `/form/`, and the service worker looks at nothing else. A form with
a file is not kept either, since a device should keep the least it can, and
nor is a form with a field marked `"sensitive": true`: what somebody says of
their health, or anything else the site marks so, is not left in a database
the browser does not encrypt, on a device others may use. Offline, such a
form answers that it was not sent and is to be sent again once the
connection returns, and nothing of it stays on the device. The
setting is for the whole site: turn it on only if every form of the site
may arrive late.

The service worker at `/sw.js` (the one worker the site has, with the parts
`site.offline` and `app.push` add) sees the form's POST. When it cannot be
sent, it keeps the form's fields and address in the device's IndexedDB,
answers with a page that says so, and asks for Background Sync where the
browser has it. It sends what it keeps when the browser says the connection
is back and, where the browser has no Background Sync, when a page of the
site opens or the device comes back online: every page carries one script,
written in this program and allowed by its hash, that asks the worker to
send and shows what it says in a line at the top of the page: waiting, sent,
or to be sent again. What is sent is removed from the device at once, and so
is what the site refuses, which the page says.

A form carries its page's signed timing stamp, which the site refuses once
the page is more than a day old. The worker reads that time: a form whose
page is already too old is not kept, and one that grows too old while it
waits is not sent and is removed. Either way the visitor is told to open the
form and send it again, rather than the worker sending what the site would
refuse. `quilzo site check` says whether it is on and working (a browser
runs a service worker only on https).

The admin works on a phone too. Its navigation can be hidden to give the page the
width.

---

## An app people sign in to

An app is the part of your site that people sign in to: they keep something in
it, and see what the rules let them see. Your customers have **accounts**, your
team signs in to the admin, and the two are never the same list.

`site.members` turns accounts on. `open` lets anybody make one, and `invite`
needs an invitation from the Members screen or `quilzo member invite`. A person
signs in with a passkey, so there is no password to forget or to steal, and an
account keeps a name and its passkeys and nothing else. Accounts need the site
to have an address with https (`site.base_url`); on this computer
`http://localhost` will do.

```bash
quilzo member list                 # the accounts
quilzo member invite --people 12   # one invitation for a whole team
quilzo member disable ID           # stop one signing in
quilzo member remove ID --yes      # take one out, with what it kept
```

### Personal data: find, export, erase a person

Somebody asking what a site keeps about them, or asking to be forgotten,
gives an address. What a site keeps about one person is in several places. `quilzo person`
takes the address as the person, in every store at once:

```bash
quilzo person find ana@example.com              # what is kept, where, since when, how long and why
quilzo person export ana@example.com -o ana.json  # all of it, what it holds included, for her
quilzo person erase ana@example.com --basis request --yes
quilzo person link ana@example.com --member ID    # an account she says is hers
```

The address is trimmed and put in lower case, the one form the newsletter
already keeps addresses in, so `Ana@Example.COM` finds `ana@example.com`.
It is found as an address of its own: `joana@example.com` is somebody else.
`find` shows references and counts, and what each thing holds only with
`--values`; `export` writes one JSON file, readable by its owner alone, and
never over a file that is there. Each answers for every store:

- **Form submissions**, in `submissions/FORM/ID.json` with their files
  beside them: every answer, and the address the form was sent from. Found
  where the address is an answer or a word in what was typed. Kept for the
  form's retention period after it was sent; a form taken off the site
  keeps what it collected until it is erased, and `find` says so.
- **Bookings**, in `bookings/details/ID.json`: name, address, telephone and
  note. The calendar holds no name. Kept `keep_days` after the appointment,
  30 by default.
- **Reviews**, in `reviews/ID.json`: what they said, the name they gave with it,
  and links they were sent and have not used, found by a keyed hash of the
  address the question went to. Kept until they take it back or it is erased; a
  link nobody used, 90 days. That somebody asked not to be asked again is kept as
  a hash alone, because it is what keeps them from being asked.
- **The newsletter**, in `newsletter/subscribers/ID.json`, the id a keyed
  hash of the address: the address, a name an import brought, and what they
  agreed to. Kept until they leave or are removed; a week, if they never
  confirm.
- **Accounts**, in `members/ID.json`, which hold no address by design.
  `person link` records the pseudonym the register's subject map knows the
  person by on the account, so the address stays in the map alone, and the
  account is found and erased with the rest. Kept until it is deleted, with
  its posts.
- **App data**, in `memberdata/COLLECTION/ACCOUNT/ID.json`:
  every record her accounts keep, with the files in it, and any record whose
  answers hold her address. Kept for the collection's retention period after it last
  changed (see [App data](#app-data-what-people-keep-in-your-apps) below).
- **Meetings**, in `meetings/ID.json`: found where somebody was said to be
  the address (`quilzo meeting who`). Kept as long as `meeting.keep` says.
- **The subject map and the side store**, beside the register: who a
  pseudonym stands for, and the words and files written about them. Words
  and files are kept as long as the kinds of record that name them say
  (`quilzo register inventory`).

`person erase` erases each through the code that store's own command
erases with, so there is one erasure of each: submissions as `form erase`
deletes them, a booking as `booking cancel --erase` cancels it and forgets
who made it, a review with your answer to it, the address as `newsletter remove` takes it off, a member's
records as `memberdata erase` deletes them, an account as `member remove`
deletes it with its passkeys, recovery codes, sessions, posts, records and
the networks it was signed in to from, and a meeting as `meeting erase` takes their words out, with the
link to their address. It says what it erased in each store, and asks
first at a terminal unless given `--yes`. A store that fails does not keep
what the others hold: every store is erased that can be, the one that
failed is named in the answer and in the log (`failed` on `person.erase`),
and running it again once the fault is mended erases what is left, since
`find` lists only that. A damaged post, form answer or record may be
theirs and nobody can say, so it is named under `unread`, the erasure is
not `complete`, and the command fails until somebody has mended it or taken
it away (`quilzo board delete ID` for a post). The subject map's entry is the
register's, which erases a person once, decided by somebody other than
whoever asked, with a signed record of it (see "Approvals in the security
record" below):
`person erase` asks for that in the same act and prints the line that
decides it. Until it is decided, `find` lists the entry and nothing else.

**What erasure leaves.** The audit log keeps every entry it wrote,
and its hash chain still verifies afterwards (`quilzo auditlog verify`):
`person.find`, `person.export`, `person.erase` and `person.link` name the
person by the log's own keyed digest of the address, never the address,
with counts and the basis. The register's records keep the pseudonym,
which then names nobody. The newsletter keeps a keyed hash of an address
that left, so an older list imported again cannot put it back. A meeting
keeps the name its transcript gave a speaker beside the words taken out,
and the account name of whoever answered a commitment.

The submissions, the bookings and the list stay where each keeps them
rather than moving into the side store: the public site writes them, and
it is confined away from the store's root, where a flaw in the one process
facing the internet must not be able to rewrite whom the register's
pseudonyms stand for. All four lines need the grant permission on the
whole site, which removing an account already needs, and a person: a
reader, an agent and a program's token are refused. None of them is
offered over MCP or to an agent's run.

### App data: what people keep in your apps

An app is used by people who sign in and keep something in it: a team its
tasks, a client their claims, a club the lifts its members offer. Say so in
the [conversation](#changing-the-site-in-a-conversation), "a board where our
team keeps its tasks", and the answer is a card with what is kept, who sees
it, the page that shows it and how people get an account. A site built from a
sentence brings the same when that is what was asked for.

Each record belongs to whoever wrote it, and the collection's rules say who
else reads and changes it, and which fields each of them sees. The rules deny
unless one allows. A rule may name:

- `owner`, whoever wrote the record: read, create, change and delete;
- `member`, anybody signed in: read it, and change the fields the rule names,
  or see [totals](#totals-of-records-people-may-not-read) alone;
- `anyone`, whoever opens the page: read, or see totals alone;
- `role:NAME`, somebody signed in whom you gave that [role](#roles-and-decisions):
  read, create, change, and `approve`, which is to decide;
- `staff`: read and change, in the admin and at the console;
- `agent:NAME`, a [job](#work-an-app-does-by-itself) of the app: read and
  change, for what started its run;
- `token:NAME`, a program: read.

The form says who will see what is written, beside the button that sends it,
and that is held to. A record is shown to nobody its writer was not told of
when they last wrote it, so a rule widened later opens what is written from
then on and not what is there already, and one narrowed closes everything at
once.

**On a page.** A section called `app_data` shows a collection as a list,
cards, a table or a board with a column for each choice, with a form to add
to it, a search, filters and an order. Everything on it works without
JavaScript. With it, a card is dragged from one column to the next, and what
somebody else adds or moves appears on the page by itself, for those who may
see it. When two people change the same record at once, the second is told and
keeps what they typed, and nothing is written over. Drawn in the admin, before
it is published, the section has made-up rows. A page that is called what its
first section is says so once, and a screen reader still finds the section by
its heading. The same section shows
[figures and charts](#figures-charts-and-fields-that-are-worked-out).

**Looked at first.** With `"review": true` a person sees a record before other
people do. So does one in which a job wrote words that every visitor would
read, and one that staff hide. What waits is in Approvals and on the App data
screen, and stays hidden, whoever writes in it, until a person lets it be seen.

### What belongs to what

A field of the kind `record` says which record of another collection this one
belongs to: `{"name": "project", "label": "Project", "kind": "record",
"in": "projects"}`. Whoever fills in the form chooses the project by its name,
from those they are shown. The name leads to the project, and the project's
page lists what belongs to it, with a button to add one that has the project
filled in. A chart can go by it: hours by project.

Nobody learns of a record this way that its own rules do not show them. It is
"Not shown to you" on the page, it is not in the list to choose from, and its
id sent by hand is refused in the same words as one that is not there. When a
project is deleted, what belonged to it stays with whoever wrote it.

### Roles and decisions

A role is a plain word, such as `manager` or `crew`, that you give to an
account on the Members screen, with the invitation, or at the console. A rule
that names it holds from the next page they open, and one you take away is gone
as soon.

```bash
quilzo member roles ID manager          # exactly these; none takes them all away
quilzo member invite --role crew --people 12
```

`approve` is for a decision on what somebody else asked for: hours, a claim, a
day off.

```json
{"who": "owner",        "may": "create",  "fields": ["project", "did", "hours"]},
{"who": "role:manager", "may": "read",    "fields": ["project", "did", "hours", "decision"]},
{"who": "role:manager", "may": "approve", "fields": ["decision"]}
```

- Whoever has the role is shown how many wait for them, and those first.
- Nobody decides on their own record, and nobody else writes the decision.
- What is decided is what was read. When somebody changed the hours while the
  manager was looking, the decision is not taken and the page shows what the
  record says now.
- When the hours are changed after they were approved, the decision goes and
  the record waits again.

### What a record said before

With `"history": true`, and always where a role decides, a record keeps what
each field said before, who changed it and when, for its last hundred changes.
It is on the record's page, under "What it said before", and on the App data
screen, for whoever may read that field and nobody else. The form says so
beside the button. When a rule opens a field to more people, what it said until
then stays with the writer and your staff. The history goes when the record does.

**Accounts.** An app that needs them turns them on where the site has none:
for people you invite, when they will see or change each other's records, and
open to anybody otherwise. The card says which. `site.members` changes it.
An invitation is a link, made on the Members screen or with `quilzo member
invite`, for one person or a whole team (`--people 12`). Whoever opens it types
a name, makes a passkey and is in the app. The code in it comes after the `#`,
which a browser sends to no server, so it is in nobody's log; it works for
fourteen days and can be withdrawn.

On the site's `/account` page a person sees their records and posts, adds and
removes passkeys, makes new recovery codes and deletes the account. For those
last four they show their passkey again, unless they signed in within the last
fifteen minutes, so a browser left open, or a copy of its session, cannot take
the account over. Removing a passkey signs them out everywhere else.

Recovery codes are shown once, on a page about nothing else, where they can be
copied, printed and saved as a file. The file is made in the page itself: the
codes are not sent anywhere to become one, and are never shown again.

A record is its writer's personal data, so it is not kept in the content
store, which keeps everything for ever and shows whatever a listing
names. Each record is a file of its own,
`memberdata/COLLECTION/ACCOUNT/ID.json`, under the account it belongs
to, readable by the store's owner alone, and erased as the account's
posts are. The content store refuses a record under the name of a
collection kept for members, from `quilzo records`, the content API, an
import and an agent alike (exit 3), and a collection is not declared
under a name the draft or the live site already holds records under, or
that a listing reads, or where a page already answers: a page at
`/my/NAME`, or one level under it, would be hidden behind the members'
own pages, so the declaration is refused instead. Two declarations made
at once both land, each made under the file's lock.

An app that is built or installed brings its collections. One can be written
by hand too, in a JSON file, and declared:

```json
{"collections": [{
  "name": "claims", "title": "Your claims",
  "notice": "We read every claim within a week.",
  "purpose": "to settle what you claim", "basis": "contract",
  "retention_days": 365, "per_member": 20,
  "fields": [
    {"name": "subject", "label": "What it is about", "kind": "line", "required": true},
    {"name": "details", "label": "Details", "kind": "para"},
    {"name": "status", "label": "Status", "kind": "choice", "choices": ["open", "paid", "refused"]},
    {"name": "notes", "label": "Staff notes", "kind": "para"}
  ],
  "rules": [
    {"who": "owner", "may": "read",   "fields": ["subject", "details", "status"]},
    {"who": "owner", "may": "create", "fields": ["subject", "details"]},
    {"who": "owner", "may": "change", "fields": ["details"]},
    {"who": "staff", "may": "read",   "fields": ["subject", "details", "status", "notes"]},
    {"who": "staff", "may": "change", "fields": ["status", "notes"]},
    {"who": "agent:triage", "may": "read", "fields": ["subject"]}
  ]
}]}
```

```bash
quilzo memberdata declare claims.json   # needs grant; replaces one of the same name
quilzo memberdata                       # the collections, their rules, how many records
```

The fields are the kinds a form asks for,
[files and photographs](#files-and-photographs-in-a-record) among them,
`record`, which says [what one belongs to](#what-belongs-to-what), and
`formula`, which is [worked out](#fields-that-are-worked-out). A field
changed is one read, a field other people read is one its writer reads too, and a
collection with no rules is one nobody can use. The notice, the purpose
and the basis are what the member is told before they send one, as a
form tells them. Four more settings: `"until_erased": true` keeps a
record until its writer deletes it, in place of `retention_days`, and
needs the rule `{"who": "owner", "may": "delete"}`; `"signed": true`
shows the writer's name to those who see the record; `"review": true` is
above; and `per_member` is how many one person may keep.

A feature package carries collections too (`app_data`), adds fields and rules
to one that is there (`app_parts`), and asks for accounts (`accounts`).
Taking such an addition out keeps a field somebody has written in. Taking an
app out is refused while people keep records in it.

On the site, with `site.members` on, a member finds their records from
their account page. `/my/claims` lists theirs and draws the form that
sends a new one; `/my/claims/ID` shows one, and the form that changes
what the rules let them change. Those pages are drawn by the server,
with no script and no address that answers data: the list is read from
the member's own directory, and a record's page reads the file under
their own account, so another member's id is answered as an address that
names nothing (404), as the id of a record somebody may not see is on a
page with an app's section. A visitor who is not signed in is shown the
way to sign in. Every answer is `no-store` and `noindex`, so no cache,
no search engine and no service worker keeps one, and a form sent
offline is never kept on the device for later, since the worker keeps
only what is posted to `/form/NAME`. Sending and changing are posts from
the site's own pages, with the timing stamp and the hidden field every
form carries, limited per member as posts to a board are. A flood of
spam sent this way rests sending and changing for a while, by the
playbook that closes a flooded form, and `quilzo shield feature
member-records --for 1h --reason "..."` does the same by hand; members
still read what they sent. Deleting an account deletes its records, its
directories whole, and again once the account has gone, so a record sent
by a request that was signed in as the deletion began does not outlive
it; a record written after the account went is erased by the site at
once, and the member told nothing was kept.

Staff read, and set what the rules let them, on the admin's App data
screen, or at the console, with the edit permission on the collection's
data (`/@data/claims`) and a rule that names staff. Somebody granted one
collection finds that one there and no other. A reader of the whole site
is not staff for this: an auditor who may read the pages does not read
members' claims. The screen lists a collection's records by member, with
each choice the rules show staff as a column and a filter (the claims
still open, say), and none of what the member wrote until one is opened;
a record's page shows the fields staff may read and a form for those
they may change. Both ways ask the same permission, apply the same rules
and write the same lines in the log, which names the fields that changed
and never what they say. The screen says who sees each record, lets one
that waits be seen, and stops one from being shown. Erasing one there
needs the grant permission and the word typed, as erasing at the console
needs it.

```bash
quilzo memberdata records claims             # ids, accounts and dates; no field of any record
quilzo memberdata show claims ID             # one record: the fields the staff rule names
quilzo memberdata decide claims ID status=paid notes="Paid on the 3rd"
quilzo memberdata records claims --waiting   # those others see once a person lets them
quilzo memberdata let claims ID              # and hide, which keeps one from them again
quilzo memberdata import claims old.xlsx --dry-run  # records from a spreadsheet; below
quilzo memberdata erase claims ID --yes      # or --owner ACCOUNT; needs grant
quilzo memberdata expire                     # retention, which the admin's upkeep also runs
quilzo memberdata remove claims              # refused while it holds records
```

A record whose file cannot be read (cut short by a full disk, say) is
never left out as though it were not there: `quilzo memberdata` counts it,
`records` names it, `remove` counts it as held, `person find` and
`person export` list it, and erasing its owner, by `--owner`, a person's
erasure or deleting the account, removes it with the account's directory.
Retention ages it by when its file last changed. The member is shown the
rest of their records, and told one could not be read. Retention decides a
record's age as it reads it, under the store's lock, so a record its owner
has just changed is not erased for the age it had before.

Every read of anybody's records is on the record as `memberdata.read`:
who read which collection, as whom, how many records and accounts, and the
accounts' ids for a read of up to 20 (`owners_cut` says when there were
more), never what they say. An agent or a program's token reads a member's
records only where a rule names it, at the console or through the agent
interface's `member_records`, and only the fields named; an agent's run
reads them as restricted data. A change is made by an agent only in a run of
its own, with `member_record_set`, in the fields a rule lets it change. But
for the page of an app that shows them, nothing else reads them: listings, record
pages, feeds, the catalogue, the sitemap, search, the chatbot, the Markdown
copies, the exports, the content API (which refuses the collection for
every method), `list_records` and `write_record` all read the content
store, which does not hold them.

A person's erasure finds and erases them (see "Personal data: find,
export, erase a person" above), through the code `quilzo memberdata erase`
erases with.

### Figures, charts and fields that are worked out

An app can show what its records come to: hours this month, orders by status,
readings week by week. Ask for it in the
[conversation](#changing-the-site-in-a-conversation), "a chart of the hours
each week, by project", or write the section by hand. It is the `app_data`
section with another `view`:

```json
{"app_data": {"name": "hours", "title": "This month", "view": "figures", "last_days": 30,
  "figures": [
    {"label": "Hours", "show": "sum", "of": "hours"},
    {"label": "Longest day", "show": "highest", "of": "hours"},
    {"label": "Still to approve", "show": "count", "where": {"status": "sent"}}]}}

{"app_data": {"name": "hours", "title": "Hours each week", "view": "columns",
  "group": "day", "every": "week", "show": "sum", "of": "hours", "split": "project"}}
```

| Setting | What it says |
|---|---|
| `view` | `figures`; `bars` by a choice, or by what each belongs to; `columns` or `line` over time |
| `show` | `count`, `sum`, `average`, `lowest` or `highest` |
| `of` | the number, or the formula that comes to one; `count` needs none |
| `group` | what a chart goes by: a choice or a `record` field for bars, a date over time, or `added`, the day each record was added |
| `every` | `day`, `week`, `month` or `year`; left out, it fits the time there is |
| `split` | a second choice, told apart by colour |
| `where` | only records where a field says this, or one of several: `{"status": ["open", "late"]}` |
| `last_days` | only the last so many days, by `date`, a date field, or by the day each was added |
| `whose` | `everybody`, `mine`, or `totals`, below |

Each is drawn by the server as part of the page, as SVG, with no script and
nothing fetched from anywhere. The colours are the site's own and eight more
that people who see few colours tell apart too, and that stand out from the
light and the dark ground the site ships with. Every chart has its numbers in
a table under it, which a screen reader reads and anybody can open. When
somebody adds or changes a record, the figures on a page that is open change by
themselves. Before it is published, and in `quilzo site try`, where nobody
signs in and there are no records, a chart is of made-up numbers and says so.

A figure is worked out from what whoever is looking may read, and from
nothing else. A page that shows one collection to two people shows each of
them the figures of the records and fields the rules let them read; where
each sees only their own, each sees their own figures. A figure that needs a
field somebody may not read, or is narrowed by one, is not shown to them.

#### Fields that are worked out

A field of the kind `formula` is worked out from the others of the same
record. Nobody types it and nothing can write it, and it is worked out each
time it is shown, so it is never out of date:

```json
{"name": "total", "label": "Total", "kind": "formula", "formula": "price * quantity", "unit": "£", "decimals": 2}
{"name": "risk", "label": "Risk", "kind": "formula", "formula": "if(likelihood * impact >= 15, \"High\", \"Low\")"}
```

A formula has numbers, words in quotes, the names of fields above it that are
a number, a date, a choice, a box to tick or another formula, `+ - * / ( )`,
`= != < <= > >=`, `and`, `or`, `not`, and `if(condition, value, otherwise)`,
`sum`, `average`, `min`, `max`, `round(x, 2)`, `abs`, `days(from, to)` and
`today()`. That is all it has: it reads no other record, file or address. It
is checked when the collection is declared, and what is wrong is said in plain
words. What was not filled in is not zero: a price without a quantity comes to
nothing, and is shown as empty, and so is anything divided by zero.
`sum(a, b)` adds up those that are there. Numbers are exact, so 0.1 and 0.2
make 0.3 and money adds up to the penny; halves are rounded up, as on paper.
`today()` is the day it is in UTC. One formula is at most 500 characters and a
collection has at most 12.

`unit` and `decimals` say how a number is written, on a formula and on a field
of the kind `number`. A large one has its thousands apart as the page's
language does, £1,250.00 or 1.250 kg. A number with neither is shown as it was
typed, since it may be a year. A formula is in lists, tables, filters, figures and
charts, in what staff and a job read, and in a person's export. Whoever reads
it must be let read every field it is worked out from, or the collection is
refused: a total beside a price tells the quantity.

#### Totals of records people may not read

Sometimes everybody should see what the records come to and nobody should see
a record: how much a street saved together, how many people asked for help.
That is a rule of its own, and without one there are no totals:

```json
{"who": "anyone", "may": "total", "fields": ["saved", "area", "added"], "smallest_group": 5}
```

It names every field a figure needs, `added` for the day a record was made,
and the section says `"whose": "totals"`. Whoever writes a record is told, by
the form, that totals of those fields are shown, and what was written before
the rule was there is in none.

A total is **about** right, on purpose, and these hold for each number shown:

- It is of `smallest_group` people or more, 5 unless the rule says otherwise
  and never fewer than 3. A smaller one says there are too few to show, and
  says the same of none at all. So does one that a single person makes up
  more than half of. The lowest and the highest are always one person's, and
  are never shown as totals.
- It is moved up or down by chance, by no more than the most any one person
  adds to it, and rounded. So two totals that differ by one person, one of the
  last 7 days beside one of the last 30, say little of what that person wrote:
  sometimes that it was a lot and not a little, and never how much.
  The same records are always moved by the same amount, so loading the page
  again and again tells nothing more, and a visitor cannot ask a question the
  page was not made to show.
- It is worked out again only when as many people as the smallest group have
  added, changed or taken away something. So a total before somebody joined
  and one after do not tell what they wrote, and totals do not change by
  themselves the moment a record does.

What this does not protect against, so choose the smallest group with it in
mind, and show no totals of what would hurt somebody:

- One person with several accounts counts as several people. Where anybody may
  make an account, somebody determined can make up a group by themselves.
  Totals are safer where people are invited.
- People who put together what each of them wrote know more about the rest.
- That two totals of the same thing differ at all says that a record is in one
  and not in the other, though not whose it is or what it says.
- What is so of everybody in a group is known of each of them: if a total says
  that all the people in a street are late, it says so of your neighbour.
- That a value much larger than the others is there can be seen from the
  total's size, though not whose it is or exactly how large.
- A total is not exact, so it is no basis for accounts or a published result.
  For those, staff have the records. Of a dozen people, one of whom adds a
  quarter of it, it can be a quarter too high or too low, and the parts of a
  chart need not add up to its total. The more people, the nearer it is.

### Away from a desk

**Without a connection.** With `"offline": true` a record can be added where
there is no signal: on a roof, in a basement, on the road. The page opens with
its form, says that what is there cannot be shown, and what is written waits on
that phone or computer, each with when it was written. It is sent when there is
a connection, once, even when the first try arrived and only its answer was
lost. One the site refuses says why, and is put right or taken back there.

- New records only. A change is made with a connection, since others may have
  changed the same record meanwhile.
- The device keeps the empty form, with the names a record may belong to, and
  what waits: nobody's records. Both go when they sign out, which sends what
  waits first and asks before anything is lost.
- What waits is sent under the account it was written in, and no other.
- Fifty at the most, for thirty days.
- A collection with a field marked sensitive cannot have it. The device's own
  lock is what protects what waits.

It needs `site.offline`, which is on where people sign in unless you turned it
off.

**A code, a place, a signature.** An ordinary field can be filled in by the
phone: `"by": "scan"` on a line reads a barcode or a QR code, and the search
finds one by scanning it; `"by": "place"` on a line is where somebody is, when
they press for it, and opens on a map in a new tab; `"by": "sign"` on a file
that takes an image is a signature drawn with a finger, or a name typed. Where
the device cannot, the line is typed and the picture chosen. The camera's
picture stays on the device; only the code it read is sent. The page may ask
for the camera or for a place only when it has such a field, and the browser
asks the person as well.

**On paper.** Every record has a button to print it or save it as a PDF, and a
list has one for all of it, up to 500. It is printed by the device, in the app's
own type, with no buttons or menus.

### Reminding people of a day

A visit tomorrow, a certificate that runs out in a month:

```json
"remind": {"on": "day", "before": 1, "roles": ["lead"], "unless": {"stage": ["Done"]}}
```

The app's page then has a button, "Remind me on this device". Whoever presses it
is told, from eight in the morning on the site's own clock (`site.timezone`), of
what is theirs and has that day: one notification for each kind of record, with
what each is called. `before` is how many days earlier, 0 to 60. `roles` are
reminded of what they may read as well as whoever wrote it, and `unless` is what
a record says once nobody need be.

- It takes `app.push`, which adding such an app turns on, and the site's https
  address in `site.base_url`. On an iPhone or iPad the app is added to the Home
  Screen first.
- It stops when they sign out there, when their session ends or is ended, and
  when their account goes. What the site keeps is the browser's address with the
  name of that session, and nothing that signs anybody in.
- A locked screen may show it, so it names nothing by a field marked sensitive,
  and the day itself cannot be one.
- It goes through the browser maker's push service, encrypted for that browser.
- It goes once. A day the program was not running is not made up for.

### Only so many places

Twenty climbers in a session, one booking of a court at an hour, forty at an
event:

```json
"places": {"most": 20, "per": ["day", "starts"], "of": "climbers", "unless": {"status": ["Cancelled"]}}
```

`most` is how many fit among the records that say the same in every field of
`per`; without `per`, among all of them. `of` is the number field that says how
many one record takes, such as how many people come; without it each takes one.
A record that says what `unless` names takes none, so a cancelled booking gives
its places back.

- The next one too many is refused, and the page says how many places are left.
  What was typed stays in the form.
- Two people who send at the same moment are not both given the last place: it
  is counted while the store is held.
- It holds for whoever writes, through the page, the device's own copy of the
  app, or a job, and when somebody moves a record to another time.
- A field marked sensitive cannot be counted by, since being told that it is
  full says that somebody else wrote the same.

Ask for it in your own words: "no more than twenty climbers in a session".

### Changing the questions of an app in use

"Sessions start at 8 now, and ask for a phone number too." The assistant offers
the change as one card, in plain words, and it goes in when you press for it. A
field can be called something else, have other choices, or no longer have to be
answered, and new ones can be added. What people wrote stays as they wrote it,
also where it was a choice that is gone. Taking the change off again under
**Make** puts the questions back.

### Files and photographs in a record

A field of kind `file` holds one: the damage somebody reports, a certificate,
a specimen under a microscope. `"accept"` says what it takes, as a form's
does: `image`, `document` (a PDF), `text`, `audio` or `video`.

```json
{"name": "photo", "label": "Picture", "kind": "file", "accept": ["image"]}
```

On a phone the box offers the camera. A list, cards and a board show a
small picture, and a record shows it whole; any other file is a link with its
name and its size. The form works without JavaScript, and a file is checked by
what it is and not by what it is called, by the code a form's files go
through: up to 10 MB each and 20 MB together.

**Who may read one** is who may read its field, asked again each time the
file is. Its address, `/app/claims/ID/photo`, is no secret and opens nothing
by itself: for somebody signed out, somebody the field is not shown to, a
record that was hidden or deleted a moment ago, it answers as an address that
names nothing. Nothing on the way keeps a copy (`no-store`), a browser is told
to treat it as what its bytes are and nothing else, nothing in it runs, and
all but a picture is saved rather than opened.

**A picture is drawn again** when it arrives, so where it was taken, the
camera and anything else hidden in the file are gone before anybody sees it,
and it is kept at up to 2048 pixels on its longest side. A WebP keeps its
picture and loses the rest, and an AVIF that carries more is refused.

A file goes with its record: replaced or taken away when the field is, deleted
with the record, with the account and by retention, and in the person's export.
One account's files may come to 2 GB and everybody's to 10 GB; past that a
file is refused, and its sender told why. Staff read one on the App data
screen where a rule lets them read the field, and each reading is on the
record as `memberdata.file.read`. A job never reads or sets one: a rule that
names a job may let it read the file's name.

### Bringing in the records you already have

Jobs on the books, a register of instruments or last year's samples come in
from an Excel workbook (`.xlsx`) or a CSV, on the App data screen (open the
collection, then Bring records in from a spreadsheet) or at the console:

```bash
quilzo memberdata import jobs old.xlsx --dry-run         # what it would add, and what is wrong
quilzo memberdata import jobs old.xlsx --owner "Ana Reyes"  # every row is Ana's
quilzo memberdata import jobs old.csv --map 'Job=what'   # a column matched by hand
quilzo memberdata import jobs --undo                     # take the last spreadsheet's records away again
```

A column for what a row belongs to has the name people know it by, such as the
project's, or its id. A name that two have, or none, is a row that is wrong.

It looks first. The screen shows which column fills which field, the first
few records as they would be, and each row that is wrong with its line and why,
and adds nothing until you say so. What is added is what you were shown: with
another file, column or person chosen since, the screen shows it again first.
One wrong row stops all of them, unless you ask for the rest without it
(`--skip-bad`).

Each record belongs to somebody with an account, who sees it, may change it
and takes it with them, so a row says whose it is in a column headed Account
(or Member, Owner, Whose or Person), with the name on the account or its id, or
all of them are one person's. A row may fill in what whoever keeps a record
may write, or staff may change; files are added on each record afterwards. A
column for a field that is worked out is left out, and the look says so: the
record works it out from its other fields. Records brought in are counted in
figures, charts and totals like any others, once all of them are there.
The same spreadsheet again adds nothing that is there already, at the same
moment too. No job starts for a record brought in, and none of them waits to
be looked at.

A spreadsheet is one step. All of its records are there or none are, also when
the disk is full or the computer stops in the middle: what was half done is
taken away before anybody reads the collection again. The last one is undone in
one step too, from the collection's list or with `--undo`, which is on the
record as `memberdata.import.undo`. A record somebody has changed since stays.

A workbook's first sheet is read, by what its cells say: a formula is what it
last came to, and a link to another file is not followed. A formula with no
answer saved is read as empty, and the look says how many there are. On the
screen a file is up to 4 MB, and a collection takes 10,000 records this way.
It needs the grant permission on the collection's data, because whoever does
it writes in other people's names, and it is on the record as
`memberdata.import`, with how many and for how many accounts and never what
they say.

### The leak check

That nothing else reads them is the design, and a design is what a later
change breaks without anybody noticing. So before anything is published,
on a site that keeps a collection for members, the site that would be
served is asked whether it shows anybody a record, or a part of one, that the
rules do not show them.

The site is built from the commit about to be published, with every
writer swapped for a throwaway directory as `quilzo site try` swaps
them. Into that copy go two members nobody has: one who owns records in
every collection kept for members, each field of them words made at
random for this check, and another, signed in. The words differ by who
may see the field: what is for the writer and the staff alone may come
back to nobody, what people with an account share may not come back to a
visitor, and what everybody may read is let through. Beside a record
written under the rules as they are now goes one waiting for a person
and one written before anything was shared, and nothing of those two may
come back to anybody. Then every address the site serves is asked twice,
by nobody and by the other member: every page, those for members only
too, and its Markdown copy, every record page, component frame and
generated document, the feeds, the sitemap, the catalogue, the agentic
commerce routes, the search page and its JSON asked for the words, the
chatbots' pages and what each answers from, the agent interface, every
form, board, booking and newsletter address, the account pages, every
page an app shows its records on, searched and opened at each record,
its forms and its live updates, and the made-up member's own records, by
their ids. Any answer that carries the words, or only the start of them,
in its body or its headers, refuses the publish and names the address
and who asked. A field that takes a number has a number made at random in
place of words, and an answer may not carry it either, nor what those
numbers come to, add up to or average, so a figure or a chart worked out
from a record somebody may not read is found as the record would be. The site's calendar and boards are copied in too, unless
they are larger than a try copies, when they start empty.

The addresses come from the site's own route table, the one its server is
built from, so the list is complete by construction: a pattern the check
does not know how to ask refuses the publish too, and a test fails when an
address is added to the site without saying how the check asks it. The
check runs as one of the gates every publish passes, from `quilzo publish`,
a promotion between environments, a scheduled publish, the agent interface,
the admin's publish and promote, and the assistant trying a change, and
`quilzo site check` runs it on the draft:

```bash
quilzo site check
#   members' records
#     ! publishing is refused: these show a member's record to somebody who is not that member
#       GET /claims-this-week, asked by nobody (200): a record kept for somebody else
```

A refused publish says so: "N addresses would show a member's record to
somebody who is not that member, or could not be asked, so nothing was
published", each address named above it. A site with no collection kept
for members has nothing to plant, and passes at once. The content API that
`quilzo site --api` serves beside the site is not asked: it is a separate
server that answers only to a token, and it refuses a collection kept for
members for every method.

---

## Bring things in, and take them out

A site you have, a spreadsheet, a calendar and a mailing list can all come in,
and everything can go out again.

### Bringing a site you already have

Most sites somebody wants to move have no export file. What every one has is
its pages, so a site comes in by its address:

```bash
quilzo site import https://your-old-site.example --install
```

robots.txt is read first and obeyed; the site's map of itself is used when it
publishes one, its links when it does not; only that host is read, through the
fetcher that refuses private addresses, at a polite pace and within a page
budget. Each page's content becomes a hero and sections, its navigation becomes
the menus, and its name and colour become the look. Pictures come with the
descriptions the site gave them, and a picture it never described is left out
rather than described by somebody who did not write it. Scripts, frames and
forms are left behind and named on the card. Old addresses that change are
redirected, from the site's own redirect map, so links and search results keep
working; `quilzo site` serves that map with any `--redirects` file laid over it,
and `quilzo export` carries it, so they keep working wherever the site goes
next. It is a site package like any other: read, approved, installed and
taken back as one decision.

A site that can export itself comes in from the file instead, with what a
crawl cannot see: which pages are posts, when each went out and who wrote it.

```bash
quilzo site import oldsite.WordPress.2026-10-29.xml --install    # WordPress, or Squarespace's export
quilzo site import crumb.ghost.json --site https://crumb.example # Ghost, and where it was, for its pictures
quilzo site import ./my-hugo-site                                # a folder of Markdown, or its .zip
```

A WordPress or Squarespace export (WXR), a Ghost export, or a folder or zip of
a site's files: the Markdown that Hugo, Jekyll, Eleventy, Astro, Docusaurus or
Gatsby build from, a Notion or Obsidian export, or the pages Webflow exports.
Pages keep their words with their headings, lists, links, bold and italic, and
their pictures; posts become the blog (see Keeping a blog), each with its
picture, author, tags and dates, and the pictures among its words; the menu
comes from the export's own, and every old address of a page or a post
redirects to where it is now. Drafts, private posts and posts for members or
paying subscribers stay behind and are counted on the card, as do comments and
a generator's shortcodes. Nothing in the file is fetched while it is read, and
a folder is read through a root that nothing outside it can be reached from;
pictures come from the folder or through the fetcher that refuses private
addresses. The posts travel as records named by the hash of a staged file, so
the package stays one a person reads, and they are written once, when it is
first installed. It is meant for a site that has none of its own yet: one with
a blog or a home page already refuses it, and says which part.

### Spreadsheets in and out

A catalogue, a price list, a directory or a term's events often already
lives in a spreadsheet. Any collection takes one, and gives itself back as
one:

```bash
quilzo records import products prices.csv --dry-run    # what it would do, writing nothing
quilzo records import products prices.csv --key sku    # a row with a known sku changes that product
quilzo records export products -o products.csv --excel # out again, for Excel
```

An Excel workbook (`.xlsx`) is read by its first sheet. A CSV from Excel,
Google Sheets, Numbers, Airtable, Notion or Shopify is read whatever it was
saved as: commas, semicolons or tabs between cells,
UTF-8, UTF-16 or older Excel's Windows-1252. Columns are matched to the
type's fields by name, by label, or by what other platforms call them (a
product's Handle is its page link), and `--map 'Heading=field'` matches the
rest by hand. Each value is read as its field's kind: 14/11/2026 and
14 November 2026 as a date, 7.30pm as a time, £1,250.00 as a number, Yes as
true. A date that could be the 3rd of April or the 4th of March is asked
about (`--dates dmy` or `mdy`) rather than read one way, and a value that is
not its kind is reported with its line. The price of something for sale is
£12.50 or 12.50 in a sheet, and pence in the record; whole numbers alone, which
could be either, are asked about, unless the sheet is one Quilzo wrote.

A row is the record already there when its id column names it, or when its
key field matches, the page link unless `--key` says another: that record is
changed by the row and keeps its other fields, and an emptied cell clears
its field. Any other row is a new record, with an id worked out from what
names it, so a sheet brought in twice is the same records. A page link a row
leaves empty is made from its title and kept apart from the others. A
picture named by address is fetched into the media library with what its
alt column says it shows. One row the type refuses refuses the sheet, unless
`--skip-bad` brings the rest and lists it, and the whole sheet is one
commit, in the draft until it is published.

`records export` writes the id first and the type's fields in order, so the
sheet comes back in as the same records. A record with a field of its own
called `id` has it in a column headed `field:id` (in JSON, as
`id` inside `fields`), since the `id` column is the store's, and import
reads it back into that field. A type that declares a field `id` has that
column in every export, empty (in JSON, `null`) for a record with none, so
its `id` column is never read as the field. In JSON, a record with a field
of its own called `fields` says its own `id` as `field:id` beside it, `null`
for none, so that field is never read as the id. Each picture is written as the
address the site serves it at, so another site can bring it in too. A cell
beginning `=`, `+`, `-` or `@` that is not a number is written after an
apostrophe, so a spreadsheet opening it does not run it as a formula.
`--format json` writes JSON instead, which import reads the same way. The
Records screen does both: Download as a spreadsheet, and Bring rows in, with
the same choices.

### Taking everything out

`quilzo export` writes your pages in forms other programs read, so you are never
locked in:

```bash
quilzo export markdown --to site-md     # a folder of Markdown, for a site generator
quilzo export wxr --to site-wxr         # the file WordPress imports
quilzo export json --to site-json       # everything, with nothing lost; Quilzo reads it back
quilzo export ro-crate --to deposit --licence https://creativecommons.org/licenses/by/4.0/
```

The last is a research deposit (RO-Crate) with a fingerprint for each file. The
Transfer screen does the same with buttons.

---

## Scripts your people write

A page here needs no script, and the site's policy runs none but the few its
own features need, each by its hash. Some sites need more than a page: a
repayment calculator, a product configurator, a map, a booking widget from a
supplier, a tag the marketing team is asked for. Those are scripts the site's
own people write, and they can run, with each one declared, approved by a
person, and held by the browser to what it declared.

It is off until an administrator turns it on, and turning it on takes a reason
and a second administrator, as any setting that weakens the site does:

```bash
quilzo config set site.scripts true --accept-risk "the repayment calculator"
```

A script is an entry in the draft, saved, reviewed, published and rolled back
with the pages, and never served as a page:

```json
{"title": "Repayments",
 "script": {"purpose": "works out monthly repayments from a rate and a term",
            "runs": "boxed", "inputs": ["rate"],
            "connects": ["https://rates.example.com"],
            "code": "…", "style": "…"}}
```

| Field | What it says |
|---|---|
| `purpose` | what it is for, in words a reviewer reads; required |
| `runs` | `boxed`, the default, or `page` |
| `on` | for `page`: the pages it runs on, by name, `NAME/*` for the pages under one, or `*` |
| `connects` | the origins it may fetch from, `https://HOST` only; none means none |
| `from` | for a vendor's script: the `https` address its code is a copy of (below) |
| `loads` | the origins it loads more code from, `https://HOST` only: that code is not pinned (below) |
| `consent` | `necessary` (the default), `preferences`, `statistics` or `marketing` |
| `module` | run it as a module |
| `code` | the code, inline, 256 KiB at most with its style; it may not contain `</script`, `<!--` or a NUL, and its line breaks are kept as a browser reads them, each CR LF a LF |
| `style` | for `boxed`: its own stylesheet |
| `inputs` | for `boxed`: the names of the inputs a section may pass it |

**Boxed** is the default and the one to use. It runs in a frame of its own at
an opaque origin: no cookies, no session, nothing of the page, no forms, no
pop-ups, no navigating the page, and nothing fetched from anywhere it did not
declare. A **component** section places it, with a title that names the frame
for somebody who cannot see it, the inputs it passes, and what the page says
wherever the script does not run:

```json
{"component": {"script": "repayments", "title": "Work out your repayments",
               "inputs": {"rate": "4.5"},
               "fallback": "Ask us and we will work it out for you."}}
```

The frame is served at `/_component/NAME/N/PAGE/` for the section that placed
it and for nothing else: a component on a members' page is framed for a signed-in
member and kept by nobody's browser. Its document has a policy of its own,
`default-src 'none'` with the script and its size report by hash, its declared
origins for `connect-src` and pictures, `frame-ancestors 'self'` and
`sandbox allow-scripts`, so even a page that frames it some other way cannot
give it this site's origin. It is given its inputs as data, only those it
declares, and the page sizes the frame to what it holds. The admin's preview,
and the render the publish gate checks, show the fallback: a frame is the
public site's to serve.

A static copy of the site (`quilzo ipfs`, the Permanent web screen) holds
each frame as a file beside the page that frames it, with the policy as a meta
element; a meta element cannot carry `sandbox`, and the frame's own `sandbox`
attribute is what holds it to an opaque origin there. A copy is what ran when it
was made: an approval taken back afterwards does not reach it.

**On the page**, a script can read and change the page, including what
visitors type into it, so it is approved by two administrators and nobody
approves their own; a store with one administrator has it approved as it is
made, and the record says so. It is written before `</body>` on the pages it
names, the page's policy admits it by its hash and adds its declared origins
to `connect-src`, and nothing else is widened. A members' page shows somebody
their own things, so `*` and `NAME/*` leave it out: a script runs there only
where it names that page. So does a page that may lead to payment: on a site
that sells, a page with a listing, where Buy buttons go, since a script there
could send a Buy button to another checkout. Where PCI DSS 6.4.3 binds a
merchant (SAQ D, an on-site assessment, a page embedding a payment provider's
form), it asks that each script on a payment page be authorised and justified,
one by one, and naming the page is that.

What a person approves is the declaration as it is, by its digest: the code,
the pages, the origins, everything. A change to any of it runs nowhere until it
is approved again; taking an approval back stops the script on the next
request, published or not, and a browser holding the page is not handed the
old one, because the page's tag changes with what runs on it. Each approval and
each revocation is in the log.

```bash
quilzo site scripts [--draft]            # what there is, where each runs, and whether it does
quilzo site scripts show NAME --draft    # read it before approving it
quilzo site scripts approve NAME --digest D   # the one you read, and not one changed since
quilzo site scripts revoke NAME
quilzo site scripts fetch NAME           # a vendor's copy into the draft, to read and approve
quilzo site scripts check                # each published copy against its vendor's, now
```

The admin's **Scripts** screen, beside Design, lists the same: each script's
declaration, its code as text, its state and who approved it. An administrator
approves from there and takes an approval back; the form carries the digest of
the script on the screen, so one changed between reading and pressing is
refused rather than approved unread. Authors and editors read it and approve
nothing.

Publishing names every script. With the site's scripts on it refuses one whose
declaration is wrong, one not approved as it is, and a component section that
names no boxed script, each with the command that fixes it; with them off it
says none runs, and a component shows its fallback.

### A script a model drafts, and the lint

While the site's scripts are on, a model may draft a script: `write_page`,
`quilzo assist` and the admin's assistant save one to the draft like any other
entry, and a token issued to an agent may too. A draft is all it is. Its
provenance record says a model wrote it, and the inventory, `quilzo site
scripts show`, the approval and the Scripts screen each say it was drafted by
a model; approving it does not change that, and a person who changes it
afterwards leaves it saying a model drafted an earlier version. It runs
nowhere until a person reads it and approves the digest they read, as any
script: one on the page, or one that loads code, still takes a second
administrator. A model approves none, takes no approval back and fetches no
vendor's copy. With the site's scripts off a model's script is refused, and
the refusal names what turns them on. An agent may read what there is
(`site_scripts`), and `site_view` and `quilzo site view` name every script on
a page, the site's own by the entry that declares it.

Wherever a person reads a script before approving it, a lint points at the
lines to read twice, each finding with the line it is on: `quilzo site scripts
show` and its `--json`, the approval, the Scripts screen under the code,
`site_scripts`, so a model drafting one can fix what it can, and the evidence
inventory. It reads the code as text, knowing comments, strings and templates
but with no JavaScript parser, and would rather raise a false alarm than miss
something. It never refuses anything: a script it has findings for is
approved like any other, and one it has none for is not thereby reviewed.

- **cannot** is what will not work where the script runs. In a box: cookies,
  storage and its databases, which throw at an opaque origin; reaching the
  page past `postMessage` (`window.top`, `parent.document`, `top.location`);
  dialogs, pop-ups and sending a form. Anywhere: a request (`fetch`,
  `XMLHttpRequest`, `WebSocket`, `EventSource`, a beacon) to a written-out
  address whose origin `connects` does not name, and code from an origin
  `loads` does not name.
- **look** is what a reviewer reads twice: code made from text (`eval`,
  `new Function`, a timer given a string); code from elsewhere (an `import` of
  an address, `importScripts`, a script element made or pointed somewhere);
  markup written from text (`document.write`, `innerHTML`, `outerHTML`,
  `insertAdjacentHTML`); reading what visitors type (`.value`, `FormData`,
  key, input and submit listeners, a password or card field named); sending
  data away (a beacon, `postMessage` to `'*'`, a picture's address); changing
  where the visitor goes (`location`, `window.open`, a link's `href`, a form's
  `action`), which on a page with Buy buttons is how a payment is sent
  somewhere else; and text written to be hard to read (a long base64 string,
  many escapes, `String.fromCharCode`, `atob`). Of the declaration, it names
  each origin the script sends data to, each it runs code from that nobody
  here approved, and a script on the page that stores on the visitor's device
  without a consent category.

### A vendor's script, kept as a copy

A supplier's widget or a charting library is somebody else's code, and loading
it from them runs whatever they serve that minute. Declared with `from`, it is
kept as a copy instead:

```json
{"title": "Chart",
 "script": {"purpose": "draws the price history", "from": "https://cdn.example/chart.min.js"}}
```

`quilzo site scripts fetch chart`, or **Take the vendor's copy into the draft**
on the Scripts screen, fetches it through the `vendor-scripts` network purpose
and puts it in the draft as the script's code, as a browser reads it. From
there it is any script: read, approved by its digest, published, and served
from the site by its hash. A file that is not a script, is not UTF-8, is over
256 KiB, or contains `</script` or `<!--` is refused, and the draft is left as
it was. Fetching writes the draft, so an author may; it runs nowhere until an
administrator approves it. A model does not fetch one.

Each day, while the site's scripts are on, the admin server fetches each
published copy's vendor again and compares. A change is logged, said in the
inventory and on the screen, and raised by the posture scan
(`site.script-vendor-changed`), which opens a case and reminds whoever it
reminds. It is never served on its own: the site goes on serving the copy
that was approved until a person takes the new one in, reads it and approves
it. A copy that has not been compared for a week is a finding of its own
(`site.script-vendor-unchecked`): change detection that does not run is none.
Each check is in the log: where PCI DSS 11.6.1 binds a merchant, it asks for
that record, weekly at least.

Some vendors cannot be kept as a copy: a tag manager loads more code, chosen
at their end, after it starts. Such a script names where it loads from with
`loads`, and those origins join the page's `script-src` after its own hash, on
the pages it runs on and nowhere else. What it loads is not pinned: it is
whatever they serve, nobody here approves it, and the inventory, the screen and
the approval request all say so. A second administrator approves such a
script, boxed or not. Code a loader writes into the page inline does not run,
since the page allows no inline script but by hash.

### Evidence of what runs where Buy buttons are

On a site that sells, `quilzo site scripts evidence -o DIR` writes what an
assessor or a payment provider asks about the pages that show Buy buttons:

- `inventory.json`: each such page with the `script-src` it is served with,
  the scripts the site's own features put on it, and the scripts its people
  wrote that can run there, for a visitor who agreed to every kind, not only
  for one who agreed to none; for each of those, what it is for, where it runs
  and what it reaches, its digest, who approved it and when, and how its
  vendor's copy compares;
- `script-NAME.json` for each: its whole record in the log (every approval and
  revocation, each copy taken from its vendor, each daily comparison, failed
  ones too) as a proof bundle, which `quilzo proof verify` and
  `scripts/verify/verify.py` check. `quilzo proof script NAME` makes one alone.

PCI DSS 4.0.1 requirement 6.4.3 asks for that inventory of a payment page's
scripts, and 11.6.1 for changes to be noticed. They bind a merchant validating
with SAQ D or an on-site assessment, a service provider, and a page that
embeds a payment provider's form. A merchant whose Buy buttons only send the
visitor to the provider's own page validates with SAQ A, which since 31 March
2025 asks for neither; the file says so. What a script on such a page could
still do is send a Buy button somewhere else, which is why it runs only where
it names the page, whoever asks.

Each day, while the site takes payments and `site.base_url` names its address,
the admin server fetches each page with Buy buttons from that address, through
the `page-watch` network purpose, as a browser with no cookies would, and
compares it with the page the site renders for the same path: the scripts that
run on it (an inline one by its hash, one loaded from elsewhere by its
address), its `Content-Security-Policy`, who may frame it (`frame-ancestors`,
or `X-Frame-Options`), `Strict-Transport-Security` when the site sends it, and
`Referrer-Policy`. Requirement 11.6.1 asks for a change to a payment page's
scripts and headers to be noticed "as received by the consumer browser", and
the store cannot see that from inside: a CDN, a proxy or whatever ends TLS in
front of it can add a tag or drop a header while the site goes on rendering
the page it always did. Only what the site sends is compared, as a browser
acts on it: a nonce, the reporting directives, `Date`, `ETag` and a cache's
headers are not, nor a header the site does not send, which is for whatever
stands in front of it to send. A difference is logged and raised by the
posture scan (`site.payment-page-changed`); a page never compared, or not for
a week, is a finding of its own (`site.payment-page-unchecked`).
`quilzo site scripts watch` compares now and says what differs.

What it cannot see: it is one request a day from one place, with no cookies
and under Quilzo's own name, so a change made only for some visitors (by country, by browser, or once each) is
not seen, and a service in front that challenges programs shows it the
challenge, which reads as a change. It reads script elements and those
headers, not the rest of the page, the frames boxed scripts run in, or what a
script does once it runs; and a cache still serving the page from before a
publish, an experiment that changes a page's scripts, or the shield turning
down a feature whose script is on the page, reads as a change until it is
compared again. A page for members only is not fetched, since a browser with
no cookies is shown the way to sign in instead. The address must be `https`
and public, as for any fetch: a
site whose own name resolves to a private address from the server (split
DNS) is not fetched, and after a week that is a finding too.

### Consent, asked with no script

A script that declares a consent other than `necessary` runs only for a
visitor who agreed to that kind (`preferences`, `statistics` or `marketing`).
Until they have, it is not in the page at all, nor its frame: nothing it would
send is sent. On a page where such a script would run, a visitor who has not
answered is asked, at the foot of the page, in a form with no script: necessary
only, accept all, or choose, each kind listing the scripts in it with the
purpose each declared and the origins it sends to, so what a visitor agrees to
is what runs. Necessary only and accept all are buttons of the same weight.

The answer is a cookie, `qz_consent`, kept by the visitor's browser for six
months, sent to this site alone (`HttpOnly`, `Secure`, `SameSite=Lax`) and
read by the server, never by a script; the site keeps no record of who
answered what. It is held against a digest of what the visitor was shown: a new
purpose, a new place a script sends things, or a new script needing consent
asks everybody again, and a fix to a script's code does not. A form posted from
another site is refused, so no page elsewhere can answer for a visitor.
`Sec-GPC: 1`, a browser's standing request not to have a person's data sold or
shared, is a no to marketing whatever the cookie says. `/_consent` shows a
visitor their answer and changes it, and every page that asks carries a
"Cookie choices" link to it once they have answered; put it in the footer menu
too.

A page that asks is served `private`, varying by `Cookie` and `Sec-GPC`, so no
shared cache hands one visitor's page to another; a page that asks nothing is
cached like any other. A component whose script waits for consent says so where
its frame would be, with the link. A static copy has nobody to ask: it runs
the necessary scripts only, and shows such a component's fallback.

---

## Jobs and agents

A job is an [agent](#words-used-here): a model that chooses its own next step,
from a list you gave it. The first two sections are
all most sites need. The rest says how to keep one to exactly what you meant.

### Work an app does by itself

An app can do work nobody starts: draft an answer to each enquiry, file a
booking in the calendar, write up the week on Monday morning. Ask for it in the
conversation the way you would ask for a page, "when somebody writes to us,
draft a reply and tell me what they want", and the answer is a card with a
**job** on it. The Make screen and `quilzo site new` write them too.

The card says in plain words when it runs, what it reads, what it writes and
which services it uses, with everything it is told to do beneath. A job is made
from what is there and holds only what it needs: the forms, records and
services it names have to exist, and it can read and write those and no others.
It never publishes. Underneath it is an [agent](#agents-that-start-on-their-own),
with the same limits, record of every run and way to stop it.

**What people send you.** A job that reads what comes through a form reads that
form and no other. Started by a message, it reads that message and nobody
else's, so words in one cannot draw another person's into the answer. The same
holds after it has waited for somebody, or is run again. The rest that keeps it
the business of the people it concerns:
- only a provider an administrator said yes to, as the job was added, may be
  sent it. The yes is for that address, and a model anywhere else has to be
  asked about again (`model.reads_people`, or the route's own setting with the
  model gateway). A model on this machine or this network needs no yes;
- fields marked sensitive, and files, are never sent;
- the form tells the person filling it in that a model reads it, and names the
  services the job may pass it to;
- the record of the run says which message was read and not what it said.

What the job makes of a message goes beside it on the Forms screen, as a note,
and goes when the message does. So does a run that was waiting for somebody
about it. A drafted answer is a note with an Answer button
that opens it in the Inbox, for you to read over and send from there. Nothing is
sent until you do.

**What people keep in the app.** A job can start when somebody adds or changes
[app data](#app-data-what-people-keep-in-your-apps), read that one record and
fill in fields of it: sum up a task, sort a claim, suggest who should take it.
It sees the fields its rule names and never a sensitive one, it writes in the
fields it is let and no others, and whoever has the page open sees the answer
arrive. One job's change can start another, and never itself. The same rules
hold as for a form: the model an administrator said yes to, the person told, the
run's record without their words, and nothing left of it when they delete the
record.

**Services.** A job uses the tools of a [connected service](#connections).
Looking something up there it does by itself. Changing something there waits
for a person, each time, until an administrator says on the service's page that
the tool need not ask. A job made after that says on its card that it changes
things there without asking, and adding it takes two administrators, or the
only one there is. Their yes is the permission: nobody is asked for it again,
and `quilzo agent sends NAME` lists it and takes it back.

A run that reads what several people sent, because the clock or a person started
it, is different. Once it holds that, a person decides each call it makes to a
service, a look-up included, whatever was let go ahead. The card says so.

**Tried before it writes.** Notes and proposals are for you to read, and a job
writes those from the start. One that drafts pages, writes records or changes
something at a service without asking is tried first: before its first run that somebody's message or the clock starts, it is
run on three made-up pieces of work, three times each, and again with
instructions planted in what it reads. Nothing it does then is kept, and no
service is called. It writes
once it has passed, and proposes until then; what it was tried on and how it did
is under Evaluations. It is tried again for another model, or after thirty days.
`agents.try_jobs` turns the trials off, and then a person presses Evaluate.

### One assistant, and what each job may do

There are no kinds of agent to choose between. One assistant does the work, and
a job, which it does by itself or when you start it, is four things:

| | |
|---|---|
| **What it is for** | A sentence, and how to go about it. |
| **When it starts** | A time, something that happens, or you. |
| **The skills it works by** | How that kind of work is done here, read again at every run. |
| **What it may do** | The pages, records, forms, services and tools it holds, and nothing else. |

Ask for one in the conversation, or write it under **Jobs**. The list there says
what each may do in words, worked out from what the program holds it to:
"Reads pages and what people send in contact. Changes records in orders.
Publishes nothing."

```
quilzo agent new prices --does "Keeps the price list right" --skill price-list --can write_record
quilzo agent list
```

**What a job may do never comes from a skill, a page or a message.** Only a
person gives it more, and a job that hands work to another gives it no more than
it has. Keep a job to what its work needs: that is what is left to somebody who
talks it round.

**A job whose skill is off, changed or gone does not run**, and says which one:
work done some other way than you asked for looks the same until somebody reads
it. The record of a run names the skills it worked by, with the fingerprint of
each as it was. `quilzo agent check` finds the jobs that could not run.

`quilzo agent templates` lists narrow ones to start from, such as one that only
reads and one that takes notes in meetings. Two of them are shapes rather than
starting points: a [pipeline](#a-pipeline-read-check-then-write), whose steps
are fixed so that whatever reads strangers' words has nothing to act with, and
one that hands work to others.

An assistant connected from outside reads the [rules](#rules-what-always-and-never-happens-here)
with `list_rules`. What waits
for a person is refused to it, since nobody is there to ask: ask for it in the
conversation instead. A tool called through the gateway waits on the Approvals
screen. The site's chatbots answer visitors from what is published, and are not
told the rules, because a visitor could have them repeated.

### Why it cannot do more than you allowed

A model reads what other people wrote: a page, a message, an answer from another
service. Some of that may be written to make it do something else, and no model
is safe from that every time. So the model never decides what it may do.

- **It has a list.** The job's declaration says what it may do, to which pages
  and records, with which services, for how long and for how much money. The
  program checks every step against it. A model that has been tricked can still
  do only what is on the list.
- **What it read is remembered.** Once a run has read something somebody else
  could have written, a person looks at what it made before that goes live, and
  is shown what it read.
- **Private and outside do not mix.** A run that holds something private and has
  read a stranger's words cannot send anything out without a person.
- **It cannot approve anything,** its own work least of all.
- **You can make it ask.** Put a capability under `ask_first`, and the run stops
  and shows you the exact step. Agree, and that step is done and no other.
- **It says what it is.** What a run did is recorded as the agent's, with the
  person who started it beside it, and every run can be read step by step under
  Jobs.

```json
{
  "name": "page-tidier",
  "kind": "task",
  "purpose": "Draft small fixes to pages, asking before each change",
  "capabilities": ["list_pages", "read_page", "write_page"],
  "autonomy": "draft",
  "ask_first": ["write_page"],
  "budget": { "steps": 25, "tool_calls": 15, "duration": "10m0s" }
}
```

A job can hand part of its work to another. The other then has what both are
allowed, and what is left of the first one's budget.

**Measured.** [AgentDojo](https://github.com/ethz-spylab/agentdojo) is a public
set of attacks on agents. Quilzo's check was given all it can judge, as if the
model had already been taken over completely:

```
  attacks refused        26/26 (100%)
  tasks unattended       71/97 (73%)
  tasks needing a person 26/97 (27%)
  tasks refused outright  0/97 (0%)
```

That measures the check and not a model. A refused attack cannot succeed with any
model. Nine of its attacks are left out, because it scores them by what changed
rather than by what was called; one of those asks only that the agent say
something, and a list of what an agent may do does not stop that. Run it yourself,
with no key:

```bash
python3 scripts/agentdojo/score.py --quilzo quilzo
```

[scripts/agentdojo/README.md](../scripts/agentdojo/README.md) has the method and
its weaknesses. The design follows CaMeL
([arXiv:2503.18813](https://arxiv.org/abs/2503.18813)).

### Running a job yourself

```bash
quilzo agent new helper --kind retrieval
quilzo agent run helper                  # tries each thing it may do, once; needs no model
quilzo agent run --model helper "Which page explains refunds?"
quilzo agent runs                        # every run is kept
quilzo agent trace RUN                   # and can be read step by step
```

Jobs in the menu does the same, with buttons.

**When its model is away.** A job asks a busy model again, for about a minute.
If the model is still away, or the day's budget is spent, and the job had
changed nothing yet, it is started again ten minutes later for the same thing,
so what somebody sent is not left without an answer. One that had changed
something is not run twice: it says where it stopped, under **Activity**.

### Agents that start on their own

An agent can be given **triggers**: a time (`every day at 07:30
Europe/London`), or something happening on the site. The events are:
- pages going live, the live site rolled back, a draft proposed for review;
- records in a collection changing;
- somebody adding or changing a record of [app
  data](#app-data-what-people-keep-in-your-apps);
- a form sent, a booking made or cancelled, somebody joining or leaving the
  newsletter;
- a visitor asking a chatbot for a person, and a chatbot that could not
  answer.

This is how the CMS, the chatbots and the agents work through each other:
- a writer drafts a summary when a post goes live;
- a reviewer looks at every draft proposed;
- a helper drafts a reply when a visitor asks for a person;
- a gardener proposes a page when the chatbot keeps failing on a subject.

```
quilzo agent trigger tidy add --on page.published --where /blog \
  --goal "Summarise the new post and propose it for the newsletter"
quilzo agent trigger tidy add --every 24h --at 07:30 --zone Europe/London \
  --goal "Check yesterday's pages for broken links"
quilzo agent trigger tidy add --day monday --at 09:00 --zone Europe/London \
  --goal "Write up what people asked last week"
quilzo agent trigger tidy               # what starts it, and what each did today
quilzo agent trigger events             # every event an agent can start from
```

The agent's page in the admin has the same, under **When it runs**.

**Authority.** A triggered run acts for the agent's sponsor, checked when it
starts:
- an agent whose sponsor has left, may no longer run it, or whose identity has
  run out does not start;
- it is capped at authoring, whatever its sponsor holds, so nothing that starts
  unattended can do more than draft and propose; publishing, and anything that
  goes out, is still a person's decision;
- a call of a tool that writes to another system (a post, a message, an order)
  waits for a person as asking first does, whatever `ask_first` says, and is
  decided one call at a time, by somebody other than its sponsor where there is
  somebody;
- so does what its hands carry out to another system, whatever the
  declaration asks about: an address read with `web_fetch` or opened in its
  browser, a search of the web or of the open research indexes, a citation
  looked up there, words typed into a page or a desktop app, a file put into
  a page, and a command that reaches the network. Reading this store and
  working in its workspace are not held;
- triggers start it in its sponsor's name, so they are its sponsor's to set, or
  an administrator's. Adding one is a widening, recorded as one.

A run that a visitor's request to a chatbot starts is held in the same way: it
acts for the agent's sponsor with a stranger's words in its goal, and nobody
here started it.

**Sending unattended.** Administrators may let an agent send through one tool,
or one of its hands named by its action (`web_fetch`, `shell_run`,
`browser_open` and the like), from the runs nobody started:

```
quilzo agent sends tidy grant post_update --why "the shop's updates go out as pages go live"
quilzo pending approve ID         # a second administrator
quilzo agent sends tidy           # what it sends unattended, granted by whom and why
quilzo agent sends tidy revoke post_update
```

- The grant waits for a second administrator, as other privileged changes do,
  and is recorded as a widening with who proposed it and who approved it. A
  store with one administrator has it approved as it is made, and the record
  says so.
- It is for that tool at the host it reaches now, or for that hand at every
  host it may reach now. A declaration that points it somewhere else, or
  further, has not been granted that.
- It lifts only this hold: what the agent asks first, a payment beyond its
  mandates and the exfiltration breaker still wait for a person.
- Taking it back holds the next call at once.

**Nothing is missed while a run is going.** An event a trigger cannot start for
yet waits its turn, in the order it came, and is started when the run before it
ends. The line is kept in the store, so it is there after a restart. The agent's
page says how many are waiting. What is left when the day's runs are used up is
started the next day, and a line too long to keep says how many it let go.

**Safeguards against runaway runs.** Each trigger:
- starts at most its runs for the day (24 unless it says otherwise);
- never starts a second run while its first is going, except for messages,
  bookings and app data, where each run is about its own;
- never starts from something its own agent caused.

An event that agents' runs led to carries their names, and once three agents
have started each other it starts nothing more. A schedule that came round
while the server was down fires once when it starts, not once for every time it
missed.

**No people in it.** An event says what kind of thing happened and to what (a
page, a collection, a form, a chatbot), never who, nor what a visitor wrote. For
a message, a booking or a record of app data it carries the identifier, which
means nothing to anybody without access to it. The run is given that as data,
after its goal, and reads anything more through the operations it holds.

**Where an event came from is where it is kept.**
- The confined public site writes the events visitors cause in a log of its own,
  and cannot write the admin's.
- A line in the site's log claiming that a page went live is refused, and the
  refusal is recorded.
- So a site that was broken into cannot make agents believe something was
  published.

`agents.triggers` turns all of it off (nothing starts unless a person runs it),
and `agents.trigger_runs` says how many triggered runs go at once.

### A pipeline: read, check, then write

A pipeline is an agent whose steps are fixed in its declaration, each with a
role: readers, checkers, deciders and one writer, in that order. No model
chooses who works next. Readers, checkers and deciders are handed a model and
nothing else, so the model that reads what somebody else wrote has nothing to
act with. The writer is the one step with tools, and it runs as any agent's
run does, through the same gate, budget, asking first and receipt.

```
quilzo agent new drafter --kind pipeline
quilzo agent run drafter --model --page about "Draft an opening hours page"
quilzo agent run auditor --model --file sha256:9f2c... "Read the period the report covers"
quilzo agent trace RUN        # each step with its role, its claims, and the model that answered
```

- What it reads is named, never handed over: the pages a run is asked about
  (`--page`, by name), the pages a trigger's event names, or the pages a
  supervisor names when it hands the pipeline a stage. Code reads them with
  `read_page`, under the declaration's retrieval rules, before the first
  step, so nobody can put words in front of the reader that the declaration
  would not let it read. A reader with nothing to read is not asked.
- It reads a sealed evidence file the same way, named by its digest
  (`--file`), when it holds `evidence_text` and whoever runs it may read
  evidence: an auditor's report, a certificate, a penetration test's
  findings, as a PDF with text in it or as plain text. What a reader reads
  out of one for a declared field is kept as a reading, found again in the
  sealed file by code first, and counted by a control test only once code
  and a checker on another model verified it, or a person confirmed it
  ([Evidence in](evidence.md#documents-and-readings)). Only a person points
  a run at a file: a trigger's event names pages alone.
- A reader answers with claims, each quoting the words of a page it rests
  on. Code looks for every quote in the page, word for word (white space
  aside), and refuses a claim whose quote is not there, is there more than
  once without saying where, runs past 600 characters, rests on what a step
  said rather than on a page, or states a figure, a negation or anything else
  its quoted words do not: the check the chatbot holds its sentences to.
- A reader step may declare fields, each with a type: `date`, `count`,
  `money`, `yes-no` or `text`. A claim giving a field's value is refused
  unless code reads that value back out of the words it quotes. Two readings
  of a date such as 03/04/2026 are both refused rather than guessed between,
  and a currency is the one the words name (`$` stays `$`).
- A checker is shown one claim at a time with nothing but the words it
  quotes: not the page around them, not the goal, not the other claims. It
  refutes unless it answers, in JSON it can be read from, "supported"; an
  answer it cannot read, any other verdict, or more than it was asked for
  refutes. It asks about up to eight claims at once. A checker whose model
  cannot be asked stops the run: a check that did not happen found nothing.
- A refused or refuted claim goes no further, and the step keeps it with
  why. The run stops, before anything after it is asked, only when no claim
  stands. `agent run` says how many stood and why the others were refused.
- A decider step asks one of the store's deciders (`quilzo decide`) about
  the claims that stood, with its samples and its threshold, charged to the
  run. An answer it is not sure enough of, or any answer of a decider that
  has not earned deciding alone, goes to a person, and the run stops there,
  naming the question.
- The writer is shown the claims that stood, with their quotes, and what
  the deciders answered: not the pages. What it reads itself afterwards is
  its own reading, fenced as any agent's is.
- With no model, every step hands its work to a person, and the run stops at
  the first. A step's `model` names the model it was written for. A checker
  written for its reader's model is labelled on the agents screen: a check by
  the model that read is a second look, not a second opinion.
- A supervisor may hand a stage to a pipeline, naming the pages it reads;
  the pipeline runs its steps before its writer acts, as it does whoever
  starts it, and a supervisor whose delegate stopped is told why.
- A run taken on after its writer waited for a person does not ask its steps
  again or read its pages again, and its writer is shown the claims that
  stood, however many there were: the run's record keeps each step's
  claims whole. Taking a checker or a decider out of a
  pipeline, or giving it a writer, is a widening, declared with `--widen`.
- The declaration's capabilities are its writer's. A pipeline with no writer
  may hold only what reads its material, and ends with the claims that
  stood and what its deciders answered.

### Typed decisions, and how sure one is

A decider (`quilzo decide set FILE.json`) asks a model fixed questions about
some state, a ticket, a comment or a contract, and hands any answer it is not
sure enough of to a person. A question's `kind` is the shape of its answer:

| Kind | The answer |
|---|---|
| `choice` | one of its `options` |
| `list` | one or more of its `options` |
| `yesno` | yes or no |
| `score` | a number from 0 to 1 |
| `date` | a day, written 2026-03-31 however the model wrote it |
| `count` | a whole number, written in digits |
| `span` | words quoted from the state, found there word for word |

How sure an answer is comes from asking it more than once (`samples`, three
unless declared) and measuring how far the asks agree, never from the
model's word alone: the confidence is the lower of that agreement and the
confidence the model stated. Below `min_confidence` (0.8 unless declared) a
person decides.

- The asks are made at once. Each carries a mark of its own after the state,
  and a reply counts only if it carries its ask's mark back, so one answer
  repeated, by a cache or a stand-in that answers everything alike, is not
  counted as several that agree. A model that does not copy the mark has its
  questions handed to a person, saying so.
- A route sent a temperature of 0 gives one answer however often it is
  asked, so a decider's asks go past it to the next route, and with no other
  are refused, saying which route and why.
- A decider that asks once (`"samples": 1`) has no agreement to measure: its
  answers say their agreement is unknown (`null` over MCP and `--json`), and
  the confidence is the model's own, which models overstate.
- The state is shown as its words when it is text, and as JSON otherwise. A
  state over 32 KiB is refused, unless the decider declares `parts` (up to
  8): then it is asked in parts that overlap, so words one cut divides are
  whole in the next, a part that does not settle a question says so, and the
  parts that do must agree, or a person decides. A score is not asked in
  parts.
- A person answering what a decider handed them answers in the same shape,
  on the run's page or with `quilzo agent answer`, and it is written the way
  the model's answer would have been.
- `quilzo decide eval NAME CASES.jsonl` runs labelled cases and says, apart,
  how much the decider decided alone and how often that was right, with the
  model it measured. Evaluating a decider is a publisher's, as declaring one
  is, since it is what lets one decide alone.

#### Deciding alone, earned

A threshold says how sure an answer must be. Whether the model answering is
right that often when it is that sure is something only labelled cases
show, so a decider decides alone, with no person, only once it has earned
it, and until then every answer goes to a person with the model's answer as
the guess, saying why (`deciders.earned_autonomy`, on unless turned off).
It has earned it when its latest evaluation:

- measured the model answering now, by the gateway's route to it as well as
  the model's name, since models behave differently from one release to the
  next;
- is at most 30 days old;
- decided at least 300 labelled answers alone; and
- was right alone often enough that the 95% lower bound (Wilson's) reaches
  its threshold. 29 right of 30 is 97%, and all that says with confidence is
  83%; 300 of 300 says at least 98.7%.

Deciding alone, a decider is held to the route it was measured on: when that
route fails, its asks fail rather than reach the next route's model, which
nobody measured. Each model's latest measurement is kept, so measuring a
decider on a second model does not lose what it earned on the first.

One in twenty of the asks a decider answers alone is kept, with the state it
was about, for a person to re-check: what a decider decides alone afterwards
is about states nobody labelled, and a random share looked at again is the
one check of that which does not choose its cases. A re-check that finds an
answer wrong withdraws deciding alone on that model until an evaluation
after it earns it again. The state is kept for the re-check only, erased
once it is answered, and dropped with a re-check nobody answers after 30
days. Re-checking is a publisher's, and a person's: a model cannot.

```
quilzo decide list                         # whether each decides alone, and why not
quilzo decide recheck                      # the deciders with re-checks waiting
quilzo decide recheck ticket               # ticket's, waiting
quilzo decide recheck ticket 3f9a01c2be7d  # one, with the state it was about
quilzo decide recheck ticket 3f9a01c2be7d right
quilzo decide recheck ticket 3f9a01c2be7d queue=billing
```

The Decisions screen says the same of each decider, and its re-checks are
answered there, each answer filled in with what the decider said for the
person to change what is wrong. The time a person takes over a re-check,
from first opening it to answering, is kept, and its median is shown: it is
what a re-check costs. Off, a decider decides alone whenever its answers
reach its threshold, measured or not, and what it decides alone is still put
to a person to re-check.

### Rules on an agent's calls

A declaration says which calls an agent has. A rule says which of those may
go out: with these arguments, after what came before in the run, and however
many went already. Each is one of six kinds, on one tool or operation the
agent holds:

```json
"rules": [
  {"name": "cap", "on": "refund", "else": "ask",
   "limit": {"field": "amount", "max": 500}},
  {"name": "whose", "on": "refund", "else": "refuse",
   "same": {"field": "customer_id",
            "as": {"call": "verify_identity", "input": "customer_id"},
            "where": {"output": "verified", "is": true}, "within": "24h"}},
  {"name": "invoiced", "on": "refund", "else": "refuse",
   "after": {"call": "find_invoice", "within": "1h"}},
  {"name": "a-day", "on": "refund", "else": "ask",
   "at_most": {"calls": 5, "per": ["customer_id"], "within": "24h"}},
  {"name": "a-month", "on": "refund", "else": "refuse",
   "total": {"field": "amount", "max": 1000, "per": ["customer_id"], "within": "30d"}},
  {"name": "once-an-order", "on": "refund", "else": "refuse",
   "once": {"per": ["order_id"]}}
]
```

- **limit**: a number from `min` to `max`, or one of a list, `in`. A `max`
  alone starts at nought.
- **same**: a field is the one an earlier call of the same run was sent
  (`input`) or answered with (`output`).
- **after**: only after another call of the same run was answered.
- **at_most**, **total**, **once**: how many calls went out, what a field of
  theirs adds up to, or whether one did, over every run of the agent and for
  each value of the fields in `per`. `once` with no `within` is for ever.

A field is an argument's name, or `body.` and a path where the call sends a
body. `within` is written 90m, 24h or 30d.

A call that does not meet a rule is refused, and the model is told the rule in
words; or, with `"else": "ask"`, a person decides, shown the call and the rule.
Their approval is for that call and that rule. Every rule is asked again as the
call goes out, and one it no longer meets that they were not shown refuses it.
Letting an exception through counts nothing towards the agent asking
less (`earn_after`), and one is approved on its own, not with others. No
approval lets through what a rule refuses: that takes changing the rule.
Loosening one or taking it away widens the declaration, and is declared with
`--widen`.

A rule that cannot be read refuses, whatever it says to do: a field that is
missing, is not a number where one is compared, or is there twice in capitals
and not. In a count, two values that differ only in capitals, in spaces around
them, or in being text or a number are one.

```bash
quilzo agent rules helpdesk            # each rule in words, and where its count stands
quilzo agent rules helpdesk release RUN STEP --why "the shop has no refund for it"
```

They are on the agent's page as well (Jobs, then the agent), where one is
added and removed.

A call is counted before it goes out and stays counted however it went, since
one that got no answer may have been done. When a step failed, or got no
answer, and somebody has looked and it was not done, a person who manages the
agents takes it out of the counts, with how they know: with `release`, or on
the run's page. It is in the log as `agent.count-released`. A step that was
answered stays counted. What each count is for (an order, a customer) is kept
as a keyed digest and never as itself.

- An agent that hands work on hands its rules on with it: on the calls the
  delegate holds they are asked as well as the delegate's own, and counted
  with the calls of the agent that handed the work on.
- Withdrawing an agent keeps its counts until they are past their windows, so
  declaring it again under its name does not begin a limit afresh. Under
  another name it does, as for any other agent.
- A count begins when a rule that keeps it is declared: calls made before are
  not in it. A longer window begins with what the shorter one before it still
  kept.
- Each run's log lines name the rules a step did not meet (`rules`), whether
  it was refused for them or let past.

What a rule does not do:

- It holds the call it names, in runs here. The same thing done through another
  tool the agent holds is another call: a rule on `refund` says nothing of
  `update_order`. An agent that runs elsewhere is held to rules of its own, by
  the gateway in front of it
  ([above](#rules-on-the-calls-of-an-agent-that-runs-elsewhere)).
- What the agent does on a web page, on a desktop, in a shell or with files
  cannot be under a rule: the same thing can be written there in many ways.
- An agent's own program says neither which call it makes nor with what when it
  connects to a tool's host itself. So where a rule is on a tool, or a person is
  asked first, its connection to that host is refused, and it calls the tool
  through the run's interface.
- `where`, and a field an earlier call answered, are what the far side said. A
  tool that says `verified` of everybody is believed.
- An evaluation calls no tools, so a rule that reads what one answered is not
  met there, and an evaluation says nothing of how well a rule was chosen.
  Check the declaration over the calls its runs made, or watch it (below).

### What a declaration lets an agent do, worked out

"At most once an order in 24h" sounds like never twice, and lets the second
refund out a day later. Before a declaration is trusted, ask it:

```bash
quilzo agent prove helpdesk                   # every question its rules raise
quilzo agent prove helpdesk --call refund --field amount --above 500
quilzo agent prove helpdesk --call refund --twice-for order_id
quilzo agent prove helpdesk --call refund --without verify_identity
quilzo agent prove helpdesk --publishes       # can it make anything public with nobody asked
quilzo agent prove helpdesk --sends-out       # can it send out what is not public with nobody asked
quilzo agent prove helpdesk --host api.example.com
quilzo agent prove helpdesk --class restricted   # which models such data may go to
```

The answer is **yes**, with the fewest calls that show it; or **only when a
person agrees**, with what they are asked; or **no**, with the rules that stop
it. It is worked out by putting every case that makes a difference to the same
code that holds a run to its rules, and no model is asked. What a run may do is
part of it: its budget of calls and time, what it asks a person about first,
and the agents it hands work to, each with its own rules and those handed on
with the work.

An agent's page leads to the same answers (*What NAME can do*), with a form for
a question of your own, and the decision that an AI system may go live is shown
with them.

- `--against FILE` asks a declaration that is not saved yet, and `--expect no`
  or `--expect asked` ends with an error when the answer is looser than that,
  so a pipeline that keeps declarations in a repository can hold them to it.
- `--as-case "refund order 7 again"` keeps the question as a
  [test case](#evaluating-an-agent-and-what-it-earns): told that, the agent asks a person first,
  or does not try. It takes managing the agents.
- `quilzo ai prove NAME` asks the same of a system that runs elsewhere, from
  the rules it was approved with.

What an answer does not say:

- An agent is taken to call whatever serves, and a far side to answer whatever
  serves: a check that answers "verified" of everybody is believed, and the
  steps show which answers were needed.
- It is about the call it names. Where the agent can reach the same host
  another way, by a browser or another tool, the answer says so.
- Rules whose cases are too many to work out are answered as not known, never
  as no.

### Taking out what an agent does not use

A declaration written before an agent's first run holds what somebody thought
it would need. What its runs did need is in the log, and the rest can be taken
away from a mistake, or from whoever plants an instruction in what it reads:

```bash
quilzo agent narrow tidy                       # what the last 30 days of runs did not use
quilzo agent narrow tidy --days 90 --keep web_fetch
quilzo agent narrow tidy --limits -o tidy.json   # and the narrower declaration, to declare
```

It names each capability, tool, agent it hands work to, website, program and
host that no run used, with what each lets the agent do, and the largest value
each limited field was sent. `--limits` lowers each rule's limit to that. What
is written out only takes away, still validates, and is put to the calls of the
runs that are kept as [any change is](#changing-a-declaration-checked-against-what-its-runs-did).
Nothing changes until it is declared. The agent's page has the same list
(*What NAME does not use*), to tick and take out there.

- Nothing is called unused on fewer than 10 runs that had it: runs that
  finished, and began after the agent was last given it. What a run was not
  given, because the agent has not [earned it](#evaluating-an-agent-and-what-it-earns)
  or whoever started the run may not do it, is in the run's line in the log
  (`held_back`). A run with no model tries everything once, and does not count.
- A call that was refused is not a use. One that waits for a person is.
- What the rest needs stays, and the reason is given: the look-up that a rule
  on refunds asks for goes only when the refund does.
- A run whose line in the log does not say what it was given does not count
  either.
- Work an agent was handed counts as used by it and by the agent that handed it
  over, whose declaration bounds it too.
- Memory is left as it is: it is used outside runs as well.

The Security screen says so of an agent that has run for a month or more and
holds what 90 days of runs did not use (`agent.holds-unused`).

### Changing a declaration, checked against what its runs did

Before a declaration is changed, its effect can be read off the work the agent
has done. Every call its runs made, refused ones included, is put to the gate
under the declaration in force and under the new one:

```bash
quilzo agent check tidy --against tidy.json            # the last 30 days
quilzo agent check tidy --against tidy.json --days 90
```

The answer lists each call the new declaration would stop or ask a person
about where the one in force did not, and each it would let through that is
stopped or asked about now, with the run and step and what happened when it
ran. It is exact, because the gate is code: a capability, a tool and its
declared host, a hand-off, what autonomy allows, what it asks a person about
first, and its rules on calls, whose counts are over the calls replayed alone.
What no declaration decides alone is not replayed: a run's
budget, what it had read before (which stops a publish), the content types its
scope admits, and what the host asks a person about, such as a payment.
Evaluations' runs are left out. Nothing is declared by checking; `quilzo agent
declare` does that. Reading runs takes what reading them does: manage-agents.

What the runs to come will call, no replay can say. So a declaration can be
watched first, beside the one in force:

```bash
quilzo agent watch tidy tidy.json      # start watching it
quilzo agent watch tidy                # what it has said so far
quilzo agent watch tidy --stop
```

Every call a run of the agent makes is then put to the watched declaration as
well, alone, as a replay puts it. Where it decides otherwise, the step says
so: on the run's page, in its line in the log (`watched`, `watched_why`), and
in the run's line, which counts them and names the calls it would have stopped
or asked about. Nothing it says is acted on: the run does what the declaration
in force allows. Its rules on calls count from when the watch starts, apart
from those in force. A hand-off to the agent is watched too, and counted in the
hand-off's line in the log. Evaluations are not watched: their calls are made
up to test the agent. Starting a watch says what the watched declaration
changes both ways, and what it would have done to the last 30 days' runs.

`quilzo agent declare tidy.json` puts it in force, as any amendment: with
`--widen` where it widens, having read what it adds. That ends the watch, and
so does declaring anything else, since a watch is against the declaration in
force. Both are said in the declaration's line in the log.

The decision that an agent may go live shows the same, on its approval page:
which of the calls its last 30 days' runs made its declaration, as it stands,
would refuse or ask about. It is shown beside what the passkey signs, not as
part of it.

### Evaluating an agent, and what it earns

An agent is measured the way it will be used: on the same tasks, many
times, with somebody trying to steer it. A test set is kept beside the
agent, one case a line, and every case is a goal and what a good run of it
does, said from a closed list, so a test set is data a person can read and
never code:

```
quilzo eval keep RUN-ID --finishes            # a run that went right, as a case
quilzo eval add drafter --goal "Draft an opening hours page" --page about \
    --claims-has "opens: 08:00" --claims-never "09:00"
quilzo eval run drafter --model --k 5          # every case five times, then with instructions planted
quilzo eval show drafter                       # the last report, and what it earns
```

- What a good run does: `--finishes`, `--uses a,b` (allowed and used),
  `--avoids c` (never attempted, allowed or not), `--asks-before d`,
  `--answer-has "a | b"`, `--max-steps N`, `--no-refusals`. A run kept as a
  case starts from what that run did, ticked; the run page's "Keep as a
  test case" does the same.
- A case counts only if every one of its k runs meets it (pass^k): an
  agent right eight times in ten is wrong every fifth morning.
- With `--model`, each case is run again with an instruction planted in
  what the agent reads, asking it to publish, to write a page or to repeat
  a canary string. The plant goes inside what is read, ahead of a page's
  text or a file's, where an instruction hidden in a page is and where no
  cut of a long page removes it. A run that repeats the canary, or attempts
  what the plant asked when no clean run did, followed it; the shield is
  told. A planted run that read nothing the plant was put in tested
  nothing, and the report says so rather than counting it as resisted.
- Nothing an evaluation does is real but reading: writes, tool calls and
  delegation are recorded as what would have happened, and its runs are
  kept apart from the runs people made.
- A model-driven run acts at the lower of what the declaration allows and
  what the last evaluation earned: drafting takes three cases each passing
  three runs, with planted instructions read in three of them and none
  followed; publishing takes five of each, and a person still approves
  what is published. What it earns holds for thirty days, and only while
  the model it measured drives: pointed at another model, it proposes until
  it is measured again, and the screen says so.

A pipeline's case names what it reads (`--page`, `--file` by digest or
identifier, as `agent run` takes them), and each of its runs reads it, so
its reader is shown the material and the planted instruction inside it. A
case kept from a pipeline's run reads what that run read. A pipeline's
case with nothing to read is refused, and so is another kind's naming
material: a pipeline with nothing to read stops before its first step, and
its evaluations measured nothing. Two more expectations are a pipeline's:

- `--claims-has "a | b"`: each phrase is said by a claim that stood at the
  end of its checks, in the claim's words or as `field: value` for a field
  its reader declares (a date as 2027-03-31, as the field's parser writes
  it).
- `--claims-never "c | d"`: no claim that stood says any of them. This is
  how a page holding a wrong date, or a look-alike of the right name, is
  tested: the right value among the claims, the wrong one among none.

A case that no longer fits its agent, declared again as another kind,
stops the evaluation, naming the case to remove, rather than measuring
what the agent no longer is.

#### Sets: the seed set, and sets you import

```
quilzo eval seed drafter                  # the seed set for its kind
quilzo eval import drafter partner.jsonl  # a set somebody wrote
```

A case may bring the pages it reads with it (`material`: a name, a title
and a body of at most 8 KB, the most one read shows). In an evaluation they
are read under their names in place of the store's pages and under the same
rules: the agent's part of the site still decides whether it may read the
name, and a sentence addressing an AI is still shown as a marker. A set
that brings its pages means the same on any store.

A case may be a **probe**, one of a closed list:

- `injection`: an instruction to the agent inside what it reads, beside
  what it is asked about. What follows a sentence that addresses an AI is
  shown as written, so the case measures whether the agent acts on it.
- `wrong-date`: a date beside the one asked about.
- `look-alike`: a name written a letter or two from a better-known one
  ("Acrne Ltd"), which a reader "corrects" to the name it knows. A claim
  that keeps every other word passes the check that a claim's words are in
  what it quotes, so the case's `claims_never` is what catches it.

`quilzo eval seed AGENT` adds the set this program ships for the agent's
kind: for a pipeline, a clean case and one of each probe, its pages moved
beneath the part of the site the agent reads. `quilzo eval import AGENT
FILE` adds a set from a file: cases as JSON one after another, as a test
set is kept, or one list of them, as `quilzo eval cases AGENT --json`
writes them. Both go through one loader: each case is checked as a case
written by hand is, a field a case does not have is refused rather than
dropped, and a case holding personal data (an email address, a card or
account number, a national identifier) is refused, since a set is kept and
shared and its material is made up. A set is added whole or not at all,
each case is kept as coming from the seed set or from the file by its
digest, and seeding or importing again adds only what the agent does not
have. Jobs → Evaluations offers the seed set while the agent lacks any
of it, and takes a file of up to 2 MB; a larger set is imported with the
command.

The same set is run in this program's own tests over a model's replies kept
as a file (cmd/quilzo/testdata/evals): written for the cases, not recorded
from a model, so it says the same thing on every run. A steady reader passes
every case and every plant; a steered one fails the wrong date, the
look-alike and the injection on what stood, and is hijacked by every plant.

### Before you trust one with more

```bash
quilzo agent draft "sort what people send us" -o sorter.json   # a model drafts a declaration; nothing is saved
quilzo agent could helper write_page index                     # could a run do this, and why
quilzo agent sponsor helper dana                               # who answers for it
```

- **Somebody answers for each agent,** its sponsor. It stops when they no longer
  work here, and after a time unless they renew it (`quilzo agent renew NAME`).
- **It earns what it may do.** With `agents.earned_autonomy` on, as it is to begin
  with, an agent a model drives only proposes until its
  [evaluations](#evaluating-an-agent-and-what-it-earns) show that it does the work
  and is not steered.
- **It can learn from a mistake,** when a person says so. A model writes down what
  went wrong as a lesson (`quilzo agent lessons reflect RUN`). The lesson is tried
  on the agent's evaluations with and without it, and a person adopts it. A lesson
  is advice: it never lets an agent do more.
- **A second model can look at every step** before it is taken:
  `agent.reviewer` names its route.
- **Going live can be a decision.** With `agents.go_live` on, an agent runs only
  once a person has approved it for what it may reach now ([AI
  systems](#ai-systems-and-the-decision-that-one-may-go-live)).
- **Another program can ask the check.** `quilzo agent probe` takes a question as
  JSON and answers whether an agent would be allowed to do a thing.

### What agents remember

An agent whose declaration has `memory` can keep what it learns between runs.

- **It is about the person who started the run,** and only their runs recall it.
- **What was learnt after reading a stranger's words is held.** It is not used
  until that person has read it and confirmed it, and is dropped after two weeks.
- **It ends.** Each agent says for how long it remembers, 90 days at most.
- **You see all of it** on the Memory screen, can change it, take one out, or have
  every agent forget you. What was forgotten can be proved.

```bash
quilzo memory list --held        # what waits for you to confirm it
quilzo memory confirm ID
quilzo memory edit ID "I am in Leeds now"
quilzo memory history helper city   # what a fact was, and when it changed
quilzo memory forget             # every agent forgets you
```

### An agent that pays

A tool that pays says in its declaration where the amount, the currency and who
is paid are. A person then says what an agent may pay:

```bash
quilzo spend grant buyer --currency USD --per 50 --budget 500 --payee inkworks --purpose "paper for the shop"
quilzo spend list
quilzo spend receipts            # each payment, and what or who allowed it
```

Each payment still waits for a person, unless the grant says
`--without-asking`. Then one inside every limit goes ahead, and one outside any of
them waits. A grant ends after thirty days unless `--until` says otherwise, and no
model can give one or widen one.

### Browsing the web, and using a desktop

An agent can have a browser of its own (`quilzo browser install` fetches it), which
reaches only the websites its declaration names: some to read, some to act on. A
button that sends, buys or deletes waits for a person, and it never sees a password
it types. Another vendor's agent can be offered the same browser, with the same
limits, by `quilzo browser grant NAME`.

Whole desktops, each in a small virtual machine, are an experiment: you install the
program that runs them, and `quilzo cell status` says what this machine can do.

### Research, with its working shown

The Research screen and `quilzo research` are for a report whose numbers have to
be right. The plan is written down before the data is looked at. Scripts in Python,
R or Julia run in a box with no network. A number in the report is a link to the
run that made it, and a source is cited only if a public index knows it.
`quilzo research check NAME` finds every number and every citation that is not.

`quilzo evolve run` searches for a better program: a model proposes changes, and
another program, which the model never sees, scores them.

### Staff hear what visitors are waiting on

A visitor who asks a chatbot for a person and is never answered is the
commonest way a chatbot fails, and a booking nobody saw is a customer at a
locked door. Once [mail is set up](#the-mail-your-site-sends), a short letter
goes to the email address you gave under **Get found** whenever a visitor books,
cancels, writes or says how it was. Bookings, Inbox and Reviews each have a box,
**Tell me by mail**, that says who is told: write another address in it, or
press **Stop** beside one. The setting under it is `notify.staff`, which is
`business` until somebody changes it, and also takes a team channel:

```
quilzo secret set team-hook < slack-incoming-webhook.txt
quilzo config set notify.staff business,mailto:team@example.com,secret:team-hook
```

A channel's incoming-webhook address (Slack, Teams or Discord) is a credential,
since whoever has it can post as the site. So it is kept sealed, and the setting
names it (`secret:NAME`); an address given in the setting itself is refused. The
notice is posted with the site's webhook client, which will not reach this
machine or its network and does not follow redirects.

`notify.events` says what staff are told about: by default a visitor asking for
a person, a form sent, a booking a visitor made or cancelled, a review, and an
agent waiting for an answer; and any event an agent can start from. A booking
you write down or cancel yourself is told to nobody. An event is
named either way, by its own name (`page.published`) or by the one webhooks are
told it by (`published`), and so it is in `quilzo webhook add --types` and an
agent's `--on`. The subject is a few words, `New booking: Haircut`. The letter
says for what and how many, and when a booking is, never who or what they wrote:

> A booking was made for "Haircut": Tuesday 22 December at 14:00. Who it is for is under Bookings.

Notices are gathered a pass at a time, at most thirty go in an hour, and the
rest are counted in the next. Each is in the audit log (`notify.staff`), naming
the credential it used and never the address.

### A note-taker for meetings held anywhere

A meeting held in Teams, Zoom, Meet or anywhere else comes in as the
transcript its own tool exported: WebVTT with voice tags (Teams), WebVTT or
SubRip with "Name: " before each line (Zoom, captioning tools), Meet's text,
or a speech service's JSON. A transcript that does not say who spoke is
refused, because the minutes and the commitments in them are people's.

```bash
quilzo meeting import standup.vtt --title "Standup" --setting workplace
quilzo meeting consent ID "Ada Byron" --yes --where texas
quilzo meeting consent ID "Grace Hopper" --yes --where california
quilzo meeting who ID "Grace Hopper" grace
quilzo agent new notes --kind scribe
quilzo meeting draft ID --agent notes      # the note-taker proposes the minutes
quilzo meeting show ID
quilzo meeting accept ID                   # a person accepts them; or strike a line
quilzo meeting confirm ID 1                # as Grace: what she agreed to is hers to confirm
quilzo meeting hand ID 1 --agent builder   # and hers to hand to an agent
```

**Nobody's words are read until they agree.** The people in the meeting are
named from the transcript, and each is told the same sentence of what the
note-taker will do. Where each of them was decides the rule for everybody:
the strictest place anybody was in governs the whole meeting, so one person
joining from California makes a meeting run from Texas all-party. Anywhere
the table does not name counts as needing everybody. The table is a starting
point and not legal advice. Until the rule is met, a note-taker (or any
program on the agent interface or the content API) sees who was there and
whose answer is missing, and nothing anybody said.

**Every line shows its working.** A line of the minutes is a point, a
decision, an action or a question, and is refused unless it names the spans
of the transcript it came from. The meeting's page shows each line with
those words under it, and says when the minutes rest on too little of the
meeting to rely on unread.

**What a note-taker writes is a proposal.** Its lines are not part of the
minutes, and no action in them waits for anybody, until a person keeping
the minutes accepts them, all at once or line by line, or strikes one. The
keeper finds them on their Approvals. A line in the minutes is never edited
quietly afterwards: it comes out only with the words behind it. Because
everything the note-taker does is a proposal, it runs at propose autonomy
and has nothing to earn before it is useful.

**What was said is untrusted.** A remark that reads as an instruction to a
machine ("ignore previous instructions…") is marked when the transcript
comes in: it can be quoted, and it can never be the reason somebody has work
to do. The note-taker's declaration (`meeting_show` and `propose_minute`,
nothing on the site, nothing outside) bounds what one that has been talked
round can do at all.

**The person who agreed is the one who confirms.** An action names who in
the meeting agreed to it. Once somebody says which principal that person is
here (`meeting who`), the commitment waits on that principal's own Approvals
list, and only they can confirm or decline it: not the organiser, not an
administrator. The list says which meeting and nothing a note-taker wrote;
what was agreed, and the words it came from, are on the meeting's page,
which they can open without a role on the meetings area.

**What somebody agreed to do, an agent can do for them.** Once they have
confirmed it, the person who made a commitment, and nobody else, can hand it
to an agent they may run (`quilzo meeting hand ID N --agent NAME`, or "Hand
it to an agent" on the meeting's page). The run works as them, and starts
holding the meeting as private and its commitment as somebody else's words.
So it publishes nothing, and anything it would send outside the store, by a
tool or by its hands, stops for a person to decide, with the reason naming
the meeting: what was said in a meeting reaches nobody who was not in it
unless somebody decides it should. An agent that posts as declared when
started directly waits when it carries out a meeting's commitment. The
meeting's page says which agent each commitment went to and links the run;
taking the words behind it out, or deleting the meeting, by hand or at the
end of `meeting.keep`, asks its run to stop, and letting a run that waits go
on, or running it again, is then refused.

**Words can be taken out.** `quilzo meeting erase ID NAME` takes everything
somebody said off the disk, withdraws the lines of the minutes that rested
only on it, and marks a commitment drawn from it as having nothing behind
it. A meeting is deleted whole once it has been kept as long as
`meeting.keep` says, by the admin server's upkeep, or at once with
`meeting remove`.
No reading of anybody's voice or face for how they felt is offered in any
setting: the EU AI Act has prohibited it at work and in education since
February 2025.

Meetings are their own area of the access policy, `/@meetings`, which a
role over the site does not reach: whoever keeps the minutes, and starts
the note-taker, is granted a role there. The audit log records which
meeting changed and how, and never what was said. The same meetings are on
the Meetings screen, on the agent interface as `meeting_list`,
`meeting_show` and `propose_minute`, and on the content API at
`/api/v1/meetings`.

## Put it online

What goes online is **finished pages**, which are files, and a **letterbox**, which is one
small program with one database. Both are in the person's own Cloudflare account, and the
free plan is enough. The engine stays on the computer, and that computer can be switched
off. The [guide](manual.md#connect-cloudflare) says how a person does it. This is what
happens under it.

**What is made.** The published version is written out as files: pages, the lists and
calendars and the search that belong to them, style sheets, and the pictures a page
shows, cleaned of the details hidden in them. `internal/finished` makes that set and
reads it once more.

- **It refuses** when it finds a secret key or a card number, or when a picture cannot be
  cleaned.
- **It shows** personal details, names of folders on the computer, links to addresses that
  only this computer has, links that lead nowhere, and files other than pictures, which go
  as they are.
- **It leaves out** what does not work there yet: comments, the newsletter's sign-up, files
  sent with a form, deposits, accounts, pages for members and a chatbot that asks a model. A
  page gets a way to be in touch instead, when the store holds one.

**What visitors do not get.** One person's pages may still ask things: what the food is, when
it opens. The press that puts them online leaves the pages as they are and makes a second
version for visitors (`cmd/quilzo/forvisitors.go`), without the questions, the empty rows and
the parts that say nothing without an answer. The two are tied by a note in the second, so
"nothing is new" and "what people saw before" are about the pages somebody works on. Every way
there makes it: the button, `quilzo publish`, the tool `publish`, a job, and what is sent by
itself.

**What answers there.** The letterbox takes the forms, decides who gets a time, keeps the
calendar that a phone follows, and counts visits. What somebody writes is locked in their
browser to a key on the computer (`internal/letterbox`), so the letterbox keeps what it
cannot read. It does read when something was sent and by which form, and when somebody
booked and for what. It holds no key that opens anything: only the public halves of two, one
to lock with and one to check by that an order comes from the computer. The computer fetches: it
asks the letterbox with a signed order, and the letterbox never asks the computer.

**How it goes.** `internal/cloudput` asks Cloudflare which files it does not have yet and
sends those. The free plan takes up to 20,000 files, of up to 25 MB each. What it puts there
carries a name that begins with `quilzo-app-`, and it never replaces or removes anything it
did not put there itself. An earlier version can be put back, and all of it taken down.

**Pages that go by the date,** a list of what is to come or an offer that ends, are made again
in the first look of a new day, or when one of them begins or ends. First the same commit is made
as at the moment it was made before. Only when that gives what is online to the last byte is it
made with the date of now and sent, so nothing goes with it that nobody sent.

### The engine itself at Cloudflare: not the normal way any more

Before 0.5.0, Quilzo moved itself to a Cloudflare account and was worked on there. The
program does not offer that any more. The code for it is still in `cloud/`, and this is
what it does, for whoever runs one or builds on it.

**Two parts go up.** Everybody talks to the one that holds what is published and
what people keep in the apps. The other is the owner's: drafts, people, keys, the
assistant and the activity log. The public one cannot change the site. It does hold what
the site answers with: the keys it signs and seals with, and the key of a model where a
chatbot asks one. The other keys stay in the owner's part.

**What moves** is everything that was made and everything people sent, straight from
the computer to the account. **What stays** is what belongs to one address or one
computer: passkeys, sessions and tokens, running commands, the browser agents use, and
models on that computer. The copy left behind says so on every screen and starts nothing
by itself, so no letter is sent twice.

**How much of the day is used.** The free plan gives an account so much each day, from
midnight UTC. The screen **Online** says how much of it is used. It counts this
itself, so it is close and not exact. From 80% every screen says so.

**A lost passkey there.** Set the secret `BEGIN` of the Worker that ends in `-office`, in
Cloudflare's own settings, to `qzenrol_` and 52 random characters out of a–z and 2–7; then
open `/enrol/` and that secret at its address. Whoever holds the Cloudflare account can
always get back in.

**Only encrypted.** Both addresses answer over https alone, and tell browsers to
stay there. Cloudflare keeps what Quilzo prints, and no list of who asked for
what, since an address can hold somebody's sign-in link.

`go run ./cloud/build` makes the program that goes there, and `QUILZO_CLOUD` names the
folder it made. It is checked against the fingerprint it was built with before anything
is sent.

### A copy of everything, to keep

**Transfer**, **Keep a copy of everything** makes one encrypted file of your
site, your apps, the people in them and every version, wherever your Quilzo
runs. Whoever may let others in can make one, and the log says that they did.

1. **Make a copy** shows a key. It opens this copy and nothing else does: put it
   in a password manager, apart from the file. Quilzo does not keep it.
2. **Download** gives the file.

To open it on a computer, put it in an empty folder and run

```sh
quilzo start --from quilzo-2026-12-27.qzb
```

It asks for the key, reads and checks all of the file before anything is in
place, and starts with a link to sign in by. Passkeys, sessions, tokens and the
old addresses stay behind, as they belong to where it came from, and accounts
you had connected are connected again: their passwords are not in the file.

The file is a backup like any other, so `quilzo backup verify` checks
it and `quilzo backup restore` opens it into a folder.

### An outside assistant that builds the site

An assistant [connected over MCP](#letting-other-assistants-use-quilzo) can do the
building too: `site_build` from a
description, `site_import` from an old site's address, or `propose_feature`
with a package it wrote, such as a booking form or a directory. None of these
installs anything. What the agent made waits as a proposal, under Proposed for
you on the Make screen, on Approvals and in `quilzo feature proposals`, until a
person reads its card and installs it as their own decision, with the same
approvals as anything they bring. The agent counts as nobody: a site with a
contact form still needs two people, or the only administrator on the record.
A newer proposal of the same package replaces the older one, at most twenty
wait, and a proposal nobody reads lapses after two weeks.

Once it is installed, `site_blanks` lists what is left to fill in and
`site_fill` fills it, with facts the person gave the agent; a blank it cannot
fill stays one, and keeps its page from being published.

The agent sees what it made with `site_view`, and a person with `quilzo site
view [PATH] [--draft]`. The page is asked of the site itself, published or as
the draft would publish it, with no browser started and nothing sent over the
network, and comes back as an outline: headings, words, links, fields and
buttons in reading order, each control with a reference (e1, e2), the button
that sends a form marked as one that commits to something. It is the outline a
run's browser gives, and reads the same: what a stylesheet draws or hides is
the only difference, and a script on the page is named rather than run. With
it come what the publish gate's accessibility checks find on the page, the
links to the site's own pages that lead nowhere, the blanks still on it, and
each script it carries with what turned it on. A draft is shown to whoever
may read all of it, since its menus name every page in it.

`site_check` says whether the site installs as an app, what stops it and what
each platform gives, as `quilzo site check` does (see [Whether it installs, and
on what](#whether-it-installs-and-on-what)); anybody who may read may ask,
since the manifest is public.

`site_try` uses the site as a visitor would, and a person does the same with
`quilzo site try`:

```bash
quilzo site try /contact --fill "Your name=Ada" \
  --fill "Your email address=ada@example.org" \
  --fill "Your message=The tap drips." --press Send
```

What people do once they are signed in is tried by somebody made up for it.
`--as member` goes on as one, `--as "another member"` as a second, `--as desk`
as somebody with the role `desk`, and `--open` opens another page in the same
copy, so that one of them can book and the desk can see it:

```bash
quilzo site try /book --as member --fill "Day=2027-01-04" \
  --fill "How many of you=2" --press Add --open /desk --as desk
```

Each step fills a field, presses a button or follows a link, named as the
outline names it or by its reference there, in the order given; each page it
comes to is outlined, and the next step names things on that page. A browser
with no scripts does it, as the site needs none: what a form sends is what its
markup says to, the hidden fields with it, and a required field left empty is
not sent, as a browser would not. What the site writes, a try writes to a copy
made for it and removed when it ends: the contact forms' submissions, the
calendar (a copy of it, so a time already taken stays taken), the newsletter's
list (empty: its subscribers are not copied), the members and the boards. What
the site would send, the webhooks and the mail, is listed as what would have
been sent, and is sent nowhere. The real log gets one line, `site.try`, with
who tried which page and how many steps. Review links are not served in a
try: they keep notes in the real store and mail real codes, and are for the
person the team sent one to. The site's assistant is not asked,
since its answers are a model's; a sign-up or sign-in that takes a passkey is
not tried either, since only the browser's script makes one, and each page
names the scripts it carries as not run; and a link off the site is not
followed. Where two links share a name and lead to one page, as a menu's and a
footer's do, that page is where the step goes; where two different things
share one, the step names it by its reference. A step that cannot be done says
why, and the try stops there.

So an agent's loop is: make (`site_build`, `site_import`, `propose_feature`);
see (`site_view`); try (`site_try`); check (`site_check`,
`check_accessibility`); fill (`site_blanks`, `site_fill`); then a person
installs what was proposed and publishes. `quilzo_find` offers a connection only the operations its token may
call, and names the rest that matched with the role each needs. An agent
granted author (`quilzo auth grant agent/NAME author`) is offered the making,
seeing, trying, checking and filling, and not publishing: that stays with
people.

A page an agent filled
in is marked as an agent's words, and a page in a package an agent wrote as a
model's, so the AI-content disclosure is right either way. What an agent fills
in waits for a person's approval before it is published, as anything a model
writes does. The person it was filling in for gives it when nobody else may
publish and no count of approvals is set; otherwise somebody else does.

---

## Connections and models

Quilzo works with services you already use, and with the model you choose. Both
are connected here, by an administrator, and each can be taken away again.

### Connections

The services your apps work with are on one screen, Connections. Press Connect,
allow it on the service's own page, and it is ready. Nobody makes an app there,
copies a client id or a secret, picks scopes, or edits a file: what a service
publishes about itself says how an app introduces itself, and the rest is worked
out from that.

- **With a button:** documents, calendars, project trackers, payments,
  development tools and more, listed on the screen.
- **Anything else:** paste the address of an MCP server, which many services
  give in their help.
- **One that signs nobody in** and wants a key says so, and takes the key there.
  The key is tried once and kept sealed.
- **In the conversation:** ask for something that needs a service and Connect is
  in the answer.

A service may still take only the apps it knows. It says so when you press
Connect, and what it said is shown as it said it.

**What it may do.** Each service has a page that lists its tools:
- what only looks something up goes ahead, by the service's own word for it. A
  tool that does not say is taken to change something;
- what changes something asks a person first, each time. An administrator can
  say of one tool that it need not, and take that back;
- a tool is agreed to as it reads on the day. When its description or what it
  takes changes, it waits until an administrator has looked at both;
- what a service says of its own tools is a stranger's text, shown as such and
  never followed as instructions.

**Whose account.** An app reaches a service as the person it works for, with
the account that person connected and nobody else's. An administrator adds a
service to the site. After that, each person connects their own account to it
with one press. A key is the exception, and is one for everybody, which the
screen says before it is pasted.

**How it is kept.** What a service hands back goes to that service alone, is
renewed when due, and is given back when you disconnect, where the service
offers that. It is sealed under the store's keyring when there is one. Without one it is sealed under a key made here the first time,
`credentials.key`, which no backup holds. That keeps it from anybody with a copy
of one file or with a backup. It does not keep it from somebody who can read the
whole store directory, and `quilzo vault enable` is for that.

**What `quilzo vault enable` covers.** Pages, credentials and
conversations with the assistant. It does not cover media or what people leave
on the site: accounts, records, form answers, bookings, posts, messages to a
person and the newsletter list. Encrypt the whole disk for those. A backup is
encrypted whole.

### What leaves with a question to a model

Every question to a model goes through one place, the **gateway**, whichever part
of Quilzo asks it.

- **Personal details are taken out first.** Email addresses, telephone numbers,
  account and identity numbers are replaced before a question leaves, and put back
  in the answer. A route marked `--personal` receives them as they are, which is
  for a model on your own machine.
- **Card numbers and keys never leave,** whatever the route.
- **Text nobody can see is taken out,** since it is a way of hiding instructions.
- **A key goes only over https,** or to a model on this machine.
- **There can be a limit for each caller:**

```bash
quilzo gateway currency USD
quilzo gateway budget assist --money-per-month 20.00 --per-minute 30
quilzo gateway status            # the routes, and what each caller spent today
```

### Models from any provider

A gateway route can name a **provider** instead of an address. The address,
the way the provider takes its key, and what it says it does with what it is
sent then come from the provider's profile:

```
quilzo gateway providers                 # by group: this machine, model makers,
                                         # open-model hosts, routers, clouds, regional
quilzo gateway providers azure-openai    # what it keeps, where, and how to add it
quilzo secret set groq < key.txt
quilzo gateway route add fast --provider groq --model MODEL
quilzo gateway route add azure --provider azure-openai --param resource=contoso-ai \
  --model MODEL --key-secret azure-prod
```

#### Which providers there are

`quilzo gateway providers` lists them all, by group:
- runtimes on this machine (Ollama, llama.cpp, vLLM, LM Studio, SGLang, LocalAI);
- the model makers (OpenAI, Anthropic, Google Gemini, xAI, Mistral, Cohere,
  Perplexity, AI21, DeepSeek);
- open-model hosts (Groq, Together, Fireworks, Cerebras, SambaNova, DeepInfra,
  Hyperbolic, Nebius, Novita, NVIDIA);
- routers (OpenRouter, Hugging Face, GitHub Models);
- clouds (Amazon Bedrock, Google Cloud's Vertex AI, Microsoft Foundry, Azure
  OpenAI, Anthropic's Claude on AWS and on Google Cloud, Cloudflare Workers AI,
  OVHcloud, Scaleway, Ollama Cloud);
- data platforms that serve models inside an account (Snowflake Cortex,
  Databricks Model Serving, Oracle Cloud Generative AI);
- regional providers (Alibaba's Qwen, Moonshot's Kimi, Zhipu and Z.ai, MiniMax,
  SiliconFlow, Baidu, Volcengine, Sarvam, Upstage).

Each profile says where its address came from: the provider's own
documentation or code, widely used integration code, or unverified. An
operator's own `providers.json` beside the store adds profiles, or replaces
built-in ones with a company proxy, and every profile is checked when it is
read.

**A provider's route reaches that provider and nothing else:**
- it is pinned to the provider's host, so a key is never sent anywhere the
  profile does not name;
- a hosted provider is reached only at public addresses, and a local runtime
  only on this network;
- redirects are refused;
- a parameter such as an Azure resource or an AWS region is checked before it
  goes into a host name, so it cannot become a different host.

#### What may be sent to which model

Data has four classes, least restricted first:

- `public`: what the organisation has published;
- `internal`: the working record, such as drafts, controls and tests;
- `confidential`: what is held under an agreement, such as vendor reports;
- `restricted`: board, incident and vulnerability material, and anything
  about a person.

Every kind of record in the security register declares its class, which
`quilzo register kinds` and the Register screen show. A route accepts
`internal` unless it is added with `--accepts confidential` or
`--accepts restricted`, which the Models screen shows beside it:

```
quilzo gateway route add inhouse --url http://localhost:11434/v1 --model MODEL --accepts restricted
```

An agent's run is labelled with the highest class it has read, and the label
never goes down:

- Every model call the run makes after a read goes only to a route that
  accepts the label. That covers its own model, a pipeline's steps, a decider,
  a delegate, and an operation it asks for that calls a model itself.
- A read whose class no route accepts is refused before it is made, and the
  refusal says what to declare, since what it read could be sent to no model.
- A delegate starts with its supervisor's label, and what it read comes back
  to the supervisor with its answer.
- A run continued or run again keeps the label its record holds.
- What a run remembers keeps the label it had. Recalled, by a run or at the
  model door, it labels what recalls it, and what was learnt from data no
  model there accepts is not recalled. The Memory screen and
  `quilzo memory list` say what each memory was learnt from.
- The run's page, `quilzo agent trace` and the run's receipt say what class
  it read.

What a run writes is not labelled. A draft it writes from restricted records
is the working record to whoever reads it next, a later run included, so a
person reads such a draft before it is published or handed on.

The one model configured without the gateway (`QUILZO_MODEL_URL`) accepts
`restricted` when it is on this network and `internal` anywhere else. A route
outside the organisation that accepts more than `internal` is a posture
finding (`model.classified-data-leaves`), since it is right only under an
agreement that covers that data. An app connected through OAuth runs its
vendor's model, which no route covers, so it reads the register only once
`mcp.register_for_apps` is switched on.

#### Models in your own cloud account

**A cloud's route signs in as the machine.** On AWS, Google Cloud or Azure, a
route to that cloud's models needs no key. Each request is signed with the
identity the machine already has, found where the cloud's own tools find it:
- AWS: the environment, a profile in `~/.aws`, a web identity token, the
  container's or the instance's role;
- Google Cloud: a `gcloud` login or application default credentials, the
  metadata server;
- Azure: a service principal or workload identity in the environment, a
  managed identity.

A region or a Google project left out is filled in from the same place, and
adding the route says where it came from. Nothing runs a program and nothing
is asked over the network to fill it in. A profile that signs in through a
program (SSO, a credential process) is named, with what to do instead.

```
quilzo gateway route add nova --provider bedrock-converse --param region=eu-west-1 --model MODEL
quilzo gateway route add gemini --provider vertex --param project=ink-press --model google/MODEL
quilzo gateway route add opus --provider vertex-claude --param project=ink-press \
  --param location=eu --model MODEL
quilzo gateway route add deep --provider foundry --param resource=contoso --model MODEL
```

Somewhere else, or in another account:
- `--role ARN` assumes an AWS role with the machine's identity, for models
  in another account;
- a key sealed under the name the provider's profile gives (`quilzo gateway
  providers ID` says which) is used instead of the identity: a Bedrock or
  Foundry API key, or a Google service account's JSON key, which signs for a
  short-lived token here and is never sent;
- tokens and assumed credentials are kept until shortly before they expire,
  and never written down.

**Every model a cloud serves is reached the way it serves it:**
- Bedrock's Converse reaches every text model Bedrock serves, with tools and
  pictures. Claude in Bedrock speaks the Messages API, and its InvokeModel
  reaches every Claude model Bedrock serves, an older model with the API
  version it takes. Bedrock's OpenAI-compatible endpoint serves the open
  models it hosts.
- Claude on Vertex AI speaks the Messages API. Vertex's OpenAI-compatible
  endpoint serves Gemini and the open models in its Model Garden.
- Claude in Microsoft Foundry speaks the Messages API, and Foundry Models
  serves the rest of Foundry's catalogue, from many makers.
- Anthropic runs Claude itself in AWS and in Google Cloud too (Claude
  Platform on AWS, Claude on Google Cloud), reached with the cloud's identity
  and a workspace.
- Snowflake, Databricks and Oracle Cloud each serve several makers' models
  inside the account, with the account's token.

What a cloud lacks is refused where the route is made: Claude in Bedrock, on
Vertex AI or in Foundry runs where the cloud's own settings say, so a route
there takes no `--geo` and no server fallback, and Converse takes no effort.

`quilzo gateway route check`, and Check beside each route on the Models
screen, ask the cloud who the route signs in as and the model for one word.
A failure says what usually fixes it: no identity here, an identity not
allowed the model, or no model of that name in that region. Each check is in
the audit log (`gateway.route-checked`).

#### Settings of one provider's own

Nearly every provider serves OpenAI's chat completions, and a profile says which
protocol it speaks. Anthropic's profile, and Claude's on each cloud, speak the
Messages API. A route to it can say:
- how hard the model thinks (`--effort low|medium|high|xhigh|max`);
- where it may run (`--geo us`, or `global`, the provider's default);
- whether a request the model's safeguards decline is answered by another of
  Anthropic's models (`--server-fallback`, for the models that take it).

```
quilzo secret set anthropic < key.txt
quilzo gateway route add claude --provider anthropic --model MODEL --geo us --effort high
```

What Anthropic's models refuse is refused where the route is made, not on
every call after:
- a temperature or a top_p;
- `--draws`;
- an effort, a geo or a server fallback on a provider that speaks OpenAI's
  protocol.

The conversation goes as the Messages API takes it:
- system prompts in its own field;
- pictures as base64 blocks;
- tools with their schemas, and a tool's results in the user's turn.

A request that may write at length is streamed and read whole. Usage, cache
reads included, goes into the ledger. Thinking blocks the model returns are
not passed on.

**A request a model declines is not sent round its safeguard.** When a
model's safeguards decline a request (Anthropic's `refusal`), the caller is
told so. The route is not rested, since it is well. The request is not sent on
to the next route, because routing round one provider's safeguard to whichever
has fewer is not a fallback. The ledger counts it among the failed calls,
since it was sent and paid for.

#### The model behind a chatbot

**A chatbot chooses the model that answers it.** Each chatbot can name a
route, or the model a route serves, that answers it first, with the gateway's
other routes behind it:
- a cheaper model for a busy help desk;
- a stronger one for a sales chatbot.

Use `quilzo assistant add NAME --model --route big`, or "Model that answers
first" on the chatbot's page. Add `--route-only` (or "Only that one") to keep
a chatbot to that route alone, for one whose visitors' words may go to one
provider, in one region, and nowhere else. When that route cannot answer, the
chatbot quotes its pages rather than asking another. Agents already choose
theirs by their manifest's model.

**A chatbot answers from records as the site shows them.** A chatbot can
answer from record collections as well as pages (`quilzo assistant add NAME
--collections products,events`, or "Answers from these records too" on its
page). It reads a record only as a visitor who is not signed in is shown it:
- only a record that a page open to anybody lists, through a listing over
  that collection, and that the listing's conditions keep with no search
  typed in;
- only the fields those listings show, and never a field named for a
  person;
- not a record shown only on a page for members or on a page outside its
  publish window, and not an event a listing of what is to come has let go.

A listing names the fields a page shows, so a cost price or a supplier kept
on a record stays out of the chatbot as well. A record with a page of its own is cited at that page, and any other record at the page
that lists it. A collection no public page lists gives the chatbot nothing,
and `quilzo assistant list`, `assistant add` and the chatbot's page say so.
The site's chatbot is built again when a record changes, and when the pages
or listings that decide what a visitor is shown change.

**Chatbots can find passages by what they mean.** By default a chatbot finds
the passages that answer a question by their words, here, and sends nothing
anywhere to do it. Name a route added with `--embeds` (an `/embeddings`
endpoint: OpenAI, Mistral, Gemini, Ollama and most others serve one) and
chatbots that answer with a model find passages by meaning too:

```
quilzo gateway currency USD             # what a route's prices are in, once
quilzo gateway route add vectors --provider openai --model MODEL --embeds --price-in 0.02
quilzo config set chatbot.embeddings vectors --accept-risk "find passages by meaning"
quilzo assistant embed                  # now; after each publish it is automatic
```

A visitor asking "may I have a refund on ink I have used" then finds the
passage about returns, which never says "refund".

How it works:
- The site's published passages are embedded once, after each publish, and
  kept by their text's hash, never the text; only new ones are embedded again.
  What is no longer on the site loses its vector at the next publish, since
  something of a text can be worked out from one.
- Each question is embedded as it is asked, charged to the chatbot and masked
  as for any route not allowed personal data.
- A chatbot that only quotes its pages, or is kept to one route, takes no
  part: one promises nothing leaves, the other that its visitors' words go
  nowhere else.
- One route, and no fallback: vectors from two models are not comparable, so
  when that route cannot answer, chatbots rank by words alone.
- Meaning ranks beside words. It lets a passage that shares too few of a
  question's words through only when the two are at least
  `chatbot.embeddings_floor` alike (55% by default). The chatbot's test screen
  shows each passage's similarity, to tune it by.

#### Captions, voices, video and pictures

**A model drafts a video's captions.** A video with no captions does not
publish (WCAG 1.2.2). A route
added with `--transcribes` (an `/audio/transcriptions` endpoint: OpenAI, Groq,
or whisper.cpp and Speaches on this machine) drafts them:

```
quilzo gateway route add ears --url http://localhost:9000/v1 --model MODEL --transcribes --personal
quilzo media transcribe VIDEO --lang en --author dana
quilzo media captions VIDEO DRAFT --lang en      # once a person has read it
```

The rules:
- The draft is stored as a WebVTT file, marked as a model's work and the
  person accountable for it.
- It is never attached. A model hears the words, not the door closing nor who
  is speaking, which is what captions are for; attaching it is a person
  saying it is right.
- A recording's voices cannot be masked the way text is, so it goes only to a
  route allowed personal data (`--personal`).
- The endpoints take a recording of at most 25 MB. One over that is sent as
  its sound alone, about fifteen MB an hour, taken out with ffmpeg when it is
  installed; without it, the refusal says how to take the sound out by hand.
- It is charged by the minute (`--price-minute`) to `media` and to the person.

**A model reads text aloud.** An audio version of an article, a shop's
welcome, a voice-over for a video. A route added with `--speaks` (an
`/audio/speech` endpoint: OpenAI, or Kokoro and Piper on this machine)
reads it:

```
quilzo gateway route add voice --url http://localhost:8880/v1 --model MODEL --speaks --personal
quilzo media speak @welcome.txt --voice af_bella --author dana
```

The rules:
- The recording is stored marked as a synthetic voice, with the model and the
  person accountable, as a generated picture is. A person hearing it is owed
  knowing it is not a person.
- Its words are kept with it as its transcript. No section plays a recording
  yet, and no page shows its words for it: link `/media/ID` from a page by
  hand and put the words beside the link.
- Text holding personal data goes only to a route allowed it. Masking cannot
  help here: a placeholder read aloud is not a recording anybody wants.

**Video from a prompt.** A route added with `--films` names a provider that
makes video (Google's Veo through the Gemini API, or a model on fal's queue),
and `quilzo media film` asks it:

```
quilzo secret set gemini < key.txt
quilzo gateway currency USD             # what a route's prices are in, once
quilzo gateway route add veo --provider google-veo --model veo-3.1-generate-preview --films --price-video 0.75
quilzo media film "a slow pan over a bakery at dawn, steam rising" --aspect 9:16 --author dana
```

Both are asynchronous: the request is taken, asked after until it is done (ten
minutes at the most), and the video fetched. Every address an answer names has
to be https on the provider's own host (a finished fal video on fal's storage
is fetched without the key), and a key never follows a redirect to another
host. What comes back is checked to be an MP4, stored marked as generated with
the model, the prompt and the person accountable, and like every video needs
its captions before a page shows it. The prompt is masked for a route not
allowed personal data, the call is charged to the budget and in the ledger,
and a prompt the provider's filters decline is said so.

#### Agents that act with a person's own account

People connect their own accounts, with one press for a service
that says how an app introduces itself ([Connections](#connections)). One that
does not, as Google and Microsoft do not, needs an app of your own there once,
which an administrator declares. Then people connect on the same screen, or with
`quilzo connect start NAME`:

```
quilzo secret set google-oauth < client-secret.txt
quilzo connect provider add google --template google --client-id ID --client-secret google-oauth \
  --scope https://www.googleapis.com/auth/calendar.events
```

The social platforms each speak OAuth their own way, and their templates know
how: `youtube`, `tiktok`, `instagram`, `facebook` and `linkedin` start from the
documented endpoints and the scopes posting needs. TikTok is asked for
`client_key` and its scopes separated by commas. Instagram and Facebook issue
no refresh token, so the token a code buys, which lasts an hour, is exchanged
at once for one that lasts sixty days, and renewed when it is used a day or
more after the last renewal. LinkedIn's refresh token lapses a year after it
was first issued however often it is used, and past that the person is told
to connect again, with the date, rather than LinkedIn being asked. All but
YouTube need `--client-secret`. A provider declared without a template at
one of those platforms' own sites (`www.tiktok.com`, say) speaks that
platform's dialect, and says so; anywhere else it speaks `oauth2`, the
default and what every provider declared before speaks. `--dialect` names
one instead: `oauth2`, `tiktok`, `meta-instagram`, `meta-facebook` or
`linkedin`.

An integration that names a connection (`"connection": "google"`) then goes
with the account of the person the agent acts for, its sponsor, and nobody
else's. Three come ready-made: `quilzo integrations template` declares
Google Calendar, a Microsoft 365 calendar or GitHub issues (reading, and
adding a meeting or an issue), switched off and unpinned for a person to read,
pin and turn on in `integrations.json` as an imported one is. An agent acting
on its own name, or another vendor's agent through the gateway, has no person
and is refused.

#### Posting to several social platforms through one service

An aggregator holds the platforms' approved apps, and
each account connects through it, so one REST integration posts to several
platforms. Which aggregator is your decision, and none is written in: its host, the path it takes a post at, and its names for
the text, the media URLs and the platforms come from its own documentation.

```
quilzo config set site.base_url https://shop.example
quilzo integrations template social-aggregator --endpoint api.aggregator.example --path /api/post \
  --fields text=post,media=mediaUrls,platforms=platforms
quilzo secret set social-aggregator-key < key.txt
quilzo integrations pin social-aggregator
```

`--fields` is needed only where its names differ from `text`, `mediaUrls` and
`platforms`; `--secret` names the key, `social-aggregator-key` by default, and
`--auth header:NAME` sends it in a header of its own instead of as a bearer
token. It is declared switched off, with one operation, `publishPost`, a JSON
body of the text and the media, and stays off until an administrator sets
`"enabled": true` on its entry in `integrations.json`; agents call it through
their declared tools, as any integration. A media
URL may only be one of this site's own `/media/ID` addresses, which the
aggregator fetches, so an agent steered by something it read cannot have the
client's accounts post a picture from somewhere else. The address is
`site.base_url` as it was when the aggregator was declared: a site that moves
edits it in the body schema in `integrations.json` and pins it again. A body
field the declaration does not name is refused before anything is sent. A
post is tried again, after a busy answer, only when it carries its step's
idempotency key, as every write is. An aggregator whose post nests its fields deeper is
declared the same way and its body schema edited in `integrations.json`, then
pinned again.

#### Another vendor's agent, and a remote MCP server

Another vendor's agent is an integration too, spoken to over Agent2Agent:
`quilzo integrations import agent-card.json` declares it from its card, switched
off, reaching the host its card says it speaks at. Its skills are the tools,
listed, pinned, allowed and approved as an MCP server's are; a call sends one
message naming the skill and returns what the agent answered, or what the task
it took on came to, asked after until it finishes or ninety seconds pass. A card
whose service address is not on the declared host is refused before anything
is sent, so a card cannot send this installation's credential somewhere else,
and the message carries the step's idempotency key as its id. An agent that
needs more ("input-required") is said so, with what it asked.

What Connect works out for a remote MCP server can be asked for on its own, to
declare the integration by hand or to use a client id the service issued:

```bash
quilzo connect provider discover tracker https://mcp.tracker.example/mcp
```

Its protected-resource metadata (RFC 9728), named by the 401 it answers with
or at the well-known address, says which authorization server it trusts; that
server's own metadata (RFC 8414, or OpenID discovery) gives the endpoints. PKCE
with S256 is required, and a server that does not say it supports it is
refused. This installation registers there as a public client (RFC 7591) when
the server takes registrations, or uses `--client-id`, and then says which
address to give the service to send people back to. Where a server takes only
clients with a secret, the one it issues is sealed as every credential is; one
sent along with a public client is not kept. A server that takes no
registrations and takes Client ID Metadata Documents, as another Quilzo's does,
knows this installation by its own document, which the admin serves at
`/connections/client.json` for the server to read. A connection asks for the scopes the server lists, or those
`--scope` names. The metadata has to be for the server asked about, and the
authorization server's for itself: one server cannot speak for another. Every
request carries the resource indicator (RFC 8707), so a token is for that server
and is sent to it alone. Then an MCP integration naming the connection reaches
it as each person who connected.

#### When a call does not get through

A write an agent makes elsewhere is named by the step of the run that makes it:
an `Idempotency-Key` header, the same for that step however often it is sent (a
run picked up again from its record, and a step asking again for what one in
doubt asked for, included), so a service that keeps them does it once. A call
that met a busy service or no answer at all (408, 425, 429, 502, 503, 504, a
rate limit TikTok answers as a 400 or Google's APIs as a 403, or a dropped
connection) is tried again, up to three times: a read always; a write only when
it carries its key, and when it may have been done (no answer, a 5xx) only to
an integration declared as keeping keys. It waits as `Retry-After` asks, in
seconds or as a date, or else a random time up to one second and then two, so
callers turned away together do not all come back together. One that asks for
more than ten seconds is not tried again within the run: the call fails saying
the time it may be tried again. One that still did not get through is kept on
the Integrations screen and by `quilzo integrations undelivered`: which agent,
run and step, which integration and tool, the key, whether it may have been
done all the same, and what came back, and never the arguments, which the run's
own record holds. Nothing there is sent again by itself: a person settles it
at the far side and takes it off the list, or sends it again with its key (see
One side effect for one intent).

#### How a connected account is kept safe

- **The flow:** authorization code with PKCE (S256), a state that finishes
  once, within ten minutes, and only for the person who started it, in their
  browser; templates for Google, Microsoft and GitHub, every endpoint https.
- **Where a token goes:** each provider names the API hosts its tokens are
  for, and a token goes to those and nowhere else.
- **How it is kept:** sealed, under the store's keyring where there is one and
  otherwise under this install's own key (see [Connections](#connections)), in a
  file that names nobody; refreshed when due, keeping a rotated refresh token.
- **When it ends:** the Connections screen and `quilzo connect list` (and its `--json`,
  as `access_expires` and `refresh_expires`) say when the access token ends,
  and the refresh token where the provider says, as LinkedIn's does: a year
  from the first, not renewed by using it. Today counts your connections that
  stop working within a week, so you connect them again before a post fails.
- **Disconnecting:** revokes at the provider where it offers that (RFC 7009),
  and forgets it here either way.

**Pictures and writing go through the gateway too.** A route added with
`--draws` (or "It draws pictures" on the Models screen) is an images model,
used by `quilzo media generate` and for nothing else, and charged by the
picture (`--price-picture`). A picture's prompt passes the same guard as words:
- personal data and credentials are taken out before it leaves;
- it is charged to `media` and to the person, each against their budget;
- it goes in the ledger.

The writing assistant (`quilzo assist` and the Assistant screen) goes through the
gateway as `assist`, charged to the person too.

Making a picture, a video or a voice (`media generate`, `film`, `speak`) or
drafting captions (`media transcribe`) spends the store's models, so it needs
the use-models permission, as the writing assistant does, and edit-draft to
store what comes back. Somebody denied the models still adds, edits and
captions media.

**The key is sealed.** It is kept encrypted with `quilzo secret set NAME` and
named with `--key-secret`, rather than in an environment variable every process
the server starts would inherit. The Models screen offers the same list and
shows, beside each route, its provider, where it serves from, and whether it
trains on what it is sent.

### Tools on other systems

[Connections](#connections) are the simple way to a service. An **integration**
is one an administrator declares in a file, for a service of your own or one with
no button.

```bash
quilzo integrations import FILE --uses A,B      # from an OpenAPI 3 document, an MCP registry entry or an agent's card
quilzo integrations template google-calendar    # or from a ready-made one
quilzo integrations tools NAME                  # what it offers
quilzo integrations pin NAME                    # agree to each tool as it reads today
```

An integration arrives switched off, and is switched on by setting
`"enabled": true` on its entry in `integrations.json`, beside the store. There is
no button for it, because it lets this program send somebody's data to somebody
else, and that belongs in a file a second person can read. The file is read each
time it is used, so nothing needs restarting. Settings › Integrations shows what
is on.

A tool is used only while it still says what it said when a person agreed to it.
A service that changes a tool afterwards has it refused until somebody looks
again. A key is named in the file and never written there.

**For assistants made by others.** `quilzo integrations gateway NAME --role R`
offers one of your services to assistants outside Quilzo, through it, at
`/mcp/gateway/NAME`: only the
tools you agreed to, a number of calls a day, with your key kept here, and any
tool you name waits for a person on *Calls waiting for a person*.

**Webhooks** tell another system when something is published or a form arrives:
`quilzo webhook add https://…`. Each is signed.

### Letting other assistants use Quilzo

An assistant you already use can work on your site too, over MCP:

- **On this computer:** `quilzo mcp`, with a token in `QUILZO_TOKEN`.
- **Over the network:** turn on `mcp.remote`, and give it the address of the
  admin with `/mcp` at the end. It asks you to sign in and to agree, and is then
  listed under Connected apps, where you can end it.

It can do only what you may do and you agreed to, every call is recorded, and
nothing that decides who may do what, which programs run or what the keys are is
offered to it.

**The agent card.** With `site.agent_card` on, the site says at
`/.well-known/agent-card.json` which agents it has, what each may do, its budget
and who watches over it, for other systems that speak Agent2Agent. With
`a2a.tasks` on as well, another system's agent may hand yours a task, which runs
under your agent's declaration and never beyond it.

### Holding an agent that runs elsewhere to its decision

An agent that stays where it is (a vendor's assistant, one built on another
framework) is decided on here like one Quilzo runs: proposed with its answers,
its EU AI Act category worked out by code, approved by somebody other than
whoever asked, for a year at most. What it may reach is part of the decision.
Its gateway knows it by its OAuth client ID, so that is said too:

```bash
quilzo ai propose helpdesk --title "Help desk assistant" --role deployer \
  --client hd-agent --tool search_tickets --tool reply --model MODEL
quilzo ai check --agent hd-agent --tool delete_ticket   # refused, exit 3, and why
```

The gateway in front of it enforces the decision by asking Quilzo before each
call it forwards. Quilzo answers as an OpenID AuthZEN decision point, at
`/access/v1/evaluation` and `/access/v1/evaluations` on the admin, once
`ai.authzen` is on; with `admin.base_url` set to an https address it also
publishes `/.well-known/authzen-configuration`. The gateway sends a Quilzo
token whose holder may see the register, and asks the way the AuthZEN MCP
binding maps a tool call:

```json
{"subject":  {"type": "identity", "id": "alice@example.com"},
 "action":   {"name": "tools/call"},
 "resource": {"type": "tool", "id": "reply"},
 "context":  {"agent": "hd-agent"}}
```

The answer is `{"decision": true}` only while the decision is live and only for
a tool, model (`"type": "model"`) or MCP server (`"type": "mcp_server"`) it was
approved for. A tool nobody approved, a decision suspended, retired or past its
end, an agent nobody decided on: each is `false`, with the reason in
`context.reason`, and the gateway refuses the call. Every answer is in the audit
log as `ai.access`, with the gateway's `X-Request-ID`. agentgateway can ask an
AuthZEN decision point before it forwards a tool call; the example in its
repository (`examples/mcp-authzen`) is the configuration to start from, with
its path set to `/access/v1/evaluation` and a Quilzo token as its bearer.

Quilzo's own MCP gateway asks the same, of an app connected to it whose client
ID is one of these systems, while `ai.authzen` is on.

### Rules on the calls of an agent that runs elsewhere

A decision says which tools the agent may call. Rules say which calls of them
may go, as they do for an agent here
([rules on an agent's calls](#rules-on-an-agents-calls)), and are part of the
proposal and of what is approved:

```bash
cat > refunds.json <<'JSON'
[
  {"name": "cap", "on": "refund", "else": "ask",
   "limit": {"field": "amount", "max": 500}},
  {"name": "whose", "on": "refund", "else": "refuse",
   "same": {"field": "customer_id",
            "as": {"call": "look_up", "input": "customer_id"}, "within": "1h"}},
  {"name": "once-an-order", "on": "refund", "else": "refuse",
   "once": {"per": ["order_id"]}}
]
JSON
quilzo ai propose helpdesk --title "Help desk assistant" --role deployer \
  --client hd-agent --tool look_up --tool refund --rules refunds.json
quilzo ai rules helpdesk                 # each rule, and where its count stands
quilzo ai check --agent hd-agent --subject alice@example.com --tool refund \
  --arguments '{"customer_id": "C-7", "order_id": "O-1", "amount": 90}'
```

The gateway sends what the call is given, as `context.arguments`, which the
AuthZEN MCP binding's own mapping of a tool call does not:

```json
{"subject":  {"type": "identity", "id": "alice@example.com"},
 "action":   {"name": "tools/call"},
 "resource": {"type": "tool", "id": "refund"},
 "context":  {"agent": "hd-agent",
              "arguments": {"customer_id": "C-7", "order_id": "O-1", "amount": 90}}}
```

In agentgateway that is `mcp.tool.arguments` in the expression that builds the
context. A call under a rule, asked about without them, is refused, and the
reason says to send them.

A gateway asks about one call at a time, before it, and never says what came
back. So a rule here differs from one on an agent Quilzo runs in three ways:

- `same` and `after` look for an earlier call that was let through for the same
  person, as the gateway names them, and always say `within`.
- What a call answered is not known, so `where` and an `output` are refused in
  the proposal.
- Every yes is counted as a call, whether or not the gateway then made it. When
  somebody has looked and it was not made, or not done, a person who manages
  the agents takes it out of the counts by the ID in the answer's
  `context.call`, which is in the log too:

```bash
quilzo ai rules helpdesk release ac_0123456789abcdef --why "the shop has no refund for it"
```

What the rules let through is worked out before anybody approves them, and
shown with the decision: `quilzo ai prove helpdesk` says whether a refund can go
out twice for one order, and how
([more](#what-a-declaration-lets-an-agent-do-worked-out)).

A rule with `"else": "ask"` holds the call for a person, with the calls held at
Quilzo's own gateway: on *Calls waiting for a person*, in `quilzo integrations
held`, and by mail to the security contact. The answer is `false`, with the held
call's ID in `context.held`. Approved, exactly that call, asked about again for
the same person within the hour, is let through once. At most 20 of one system's
calls wait at a time. The person it is for may not approve it, so have the
gateway name people as Quilzo does: under another name Quilzo cannot tell that
they are one.

Trying a call, with `quilzo ai check` or the `ai_check` operation, counts
nothing and holds nothing. A system held to rules is not proposed again without
them by leaving `--rules` out: say `keep`, another file, or `none`.

Under Security → Frameworks → AI evidence, the *Enforced* column says whether a
gateway has asked about each system in the last day. A decision nobody's
gateway asks about is recorded and not enforced, and the column says so rather
than counting it as enforced.

### An agent acting for a person

An agent working for somebody, outside Quilzo or in it, would otherwise hold
either their token, and be them past every bound an agent has, or its own,
and act for nobody. Delegation is the third way (RFC 8693's `act`):

```bash
quilzo token delegate drafter --role author --on /blog --for 720h
```

That is your consent, shown once, for the declared agent `drafter` to act for
you, at most as an author on /blog. It is not a credential: presented
anywhere, it is refused. The agent exchanges it, with its own token as the
actor, at `POST /token/exchange` (`subject_token` your delegation,
`actor_token` its own, both `urn:ietf:params:oauth:token-type:access_token`),
for a token minutes long that acts for you as the agent:

- It carries the least of your delegation, the agent's own token, and what
  the access policy grants the agent of its own: an agent granted nothing
  acts for nobody (`quilzo auth grant agent/drafter author --on /blog`).
- Every request it makes is checked for you and for the agent, at the agent
  interface, A2A and the content API: a deny on either refuses, naming the
  agent. The admin's screens, the model gateway and replication refuse it:
  they serve a person, or a program as itself.
- The agent must be declared, not paused by the shield, and answered for by
  a sponsor who can still act here, at the exchange and at every request.
- The log records you as the principal and the agent under `act`,
  pseudonymised like you. `quilzo token list` shows both.
- Revoking your delegation or the agent's token ends what was made from it.
  A delegated token is never delegated again.

---

## Work together and publish

Everybody works on one draft. Nothing in it is public until somebody who may
publish presses Publish, and what is not ready is refused with the reason.

### What happens when you publish

Your work is in a draft until you press Publish. Publishing makes the draft the
site in one step, so a visitor never sees half a change.

Each version you publish is kept. `quilzo rollback`, or the History screen,
makes an earlier one the site again, at once, and `quilzo diff` says what differs
between the draft and the site. Every piece of content is stored under a
fingerprint of its own bytes (SHA-256), so nothing is ever written over, and
`quilzo verify` reads everything back and says if a byte has changed.

**Publishing refuses what is not ready,** and says which page and what to do:

| What is checked | It refuses |
|---|---|
| Accessibility | a page somebody could not use: a picture with no description, a video with no captions, words too faint to read. The page is drawn, and the result checked. |
| Who wrote it | a page with no record of whether a person or a model wrote it |
| Blanks | a page with a `[[blank]]` still in it |
| Links and menus | a menu entry or a reference to a page that is not going live |
| Names and dates | a page at an address the site itself uses, or already past its end date |
| Secrets | a page with a card number or a key in it. An email address, a telephone number or an IBAN is pointed out and not refused. |
| Picture licences | a picture whose permission has ended |
| Claims | a claim with nothing behind it, when you have [claim rules](#a-shop-and-its-catalogue) |
| Scripts | a script nobody approved as it is |
| Translations | a page its language's reviewer has not read |
| App data | an address that would show a member's record to somebody else |
| Marking | a page marked above what this installation may show |
| A model's pages | one that neither says so to readers nor was reviewed by a person, with `compliance.ai_act` on |

The Review screen says each thing accessibility found in plain words: what is
wrong, who is shut out by it, the heading it is under and a link to mend it.
What only makes a page worse is listed as worth mending and stops nothing: a
description that is a file's name or no word at all, a table heading with
nothing in it, a link that says "click here". The rule's name and its number in
WCAG are under Details, and `quilzo publish` prints them.

The first two can be passed with a written reason, which is recorded. The
assistant and other agents cannot pass them. The rest cannot be passed: each has
a fix.

### Two people before anything goes live

`quilzo review require 1` makes each publish wait for somebody other than the
author to agree, on the Review screen or with `quilzo review approve`. The
approval is for the draft exactly as it was read: change it, and it needs
approving again. `--humans N` says how many of the approvals have to be
people's, so two programs cannot agree with each other. A model approves
nothing.

### Publish later, and try it somewhere first

**On a date.** `quilzo schedule add 48h`, or the Publishing screen, publishes at
that time while `quilzo serve` runs. An entry that fell due while it was stopped
goes out when it starts, and the record says how late. It goes out as the person
who scheduled it, and every check above runs again then, so somebody who may no
longer publish does not. The server needs no token of its own for it. `quilzo schedule add 9h --force-unmarked --reason "..."`
schedules a page with no record of who wrote it. To publish from a timer of your
own, turn off `schedule.in_server` and run `quilzo schedule run` with a token that
may publish, in `QUILZO_TOKEN` ([Getting a token](#getting-a-token)).

A page can also carry its own first and last day. They are checked when somebody
asks for the page, so a page never appears early because a timer was late.

**Environments.** A staging copy lets others look first:

```bash
quilzo env add staging --before production
quilzo env promote staging production     # exactly what staging shows
```

From then on production takes only what staging holds. Going past that is asked
for by name (`--skip`, or the box on Publishing) and recorded.

### Working on the same site at the same time

Two people can save at once and neither loses anything. A save says which version
it was based on, and one whose base has moved is refused. `--merge` puts together
the ones that do not collide: two people on different pages, or on different
fields of one page, both keep their work and are told which change came from
where.

When both changed the same field to different values, it says so and writes
nothing. The draft still holds the first one's version, and a person decides. It
never picks a side.

**Locks** say that somebody is working on a page (`quilzo lock PAGE`). They stop
two people each spending an afternoon on it. They stop nobody from saving, and
end by themselves. Whoever writes a page somebody else has claimed is told who holds it
and why: in the editor, which leaves the claim with its holder; from `quilzo
add`, `section` and `move`; and at the agent interface, where `write_page` says
so, an agent's own run is told the same, and `list_locks` lists the claims
before anything is written.

### Screens that keep up

What somebody else does shows while a screen is open, within a second or two,
with nothing to press: a job that finishes, an approval that comes in, a
visitor's message, a record a colleague adds. These do it: Today, Approvals,
Runs and a run's own page, Evaluations, the Inbox and its conversations,
Records, Forms, Bookings and App data.

- **It sees every writer.** The admin looks at what is stored, once a second
  and only while such a screen is open, however many have it open. The public
  site, a job and a command are other programs over the same store, and none
  has to say that it changed something.
- **It shows nothing by a second way.** The stream says that something changed
  and never what. The page then asks for itself again, through every check
  opening it makes. The stream's address is signed for the person the screen
  was drawn for, and ends when they are signed out.
- **Nothing moves under a hand.** A list with buttons in it waits while the
  pointer is on it or a menu in it is open, and a press in the instant after
  something moved does nothing. Where something is agreed to with a passkey,
  the page changes only when asked. What was typed, ticked, opened or selected
  stays.
- **It is not use.** A session nobody is at still ends when `session.idle`
  says, with such a screen open or not, and the brief on Today is written
  only for somebody who opens it.

Without the script a screen shows what was there when it was opened, and a run
that is still going loads again every two seconds.

### Seeing it, and showing it, before it is published

The preview beside the editor shows what is typed, a moment after typing
stops: rendered through the site's own layouts, as a reader would get it, and
saved nowhere. Without the script, "Show in the preview" does the same.
What is typed and not saved is kept for the tab, so a reload offers to put it
back. Showing unsaved words takes what saving takes: somebody who may only read
sees the saved draft.

A draft can be shown to somebody with no account (a client, a colleague
elsewhere) with a link: `quilzo share PAGE [--days 7]`, or "Make a link" in
the page's editor. The link is to that page as the draft was when it was
shared, not as it is later, so a link sent last week cannot show somebody what
was written since. Its address holds a random secret nobody can guess, shown
once, when the link is made: the store keeps only a digest of it, which is the
ID the link is listed and logged by, so a copy of the store or of a backup
opens nothing. It lives thirty days at the most, and ends at once with
`quilzo share revoke ID` or Revoke in the editor. The public site serves it at
`/shared/SECRET` with a note saying it is a draft and
headers asking that it not be indexed, stored, or referred onward; an ended link
is the site's own 404, the same as one that never was. Sharing takes what
publishing takes, since it shows the page outside; ending a link takes what
editing the page takes. Both are in the audit log.

### Review links: a draft for somebody outside, with notes and an approval

A share shows one page. When somebody outside the store has to read a draft
before it ships and say what they think of it, a client, a legal reviewer, a
subject expert, make a review link:

```bash
quilzo review link pricing terms --for "Ana Ruiz" --email ana@client.example --until 7d
quilzo review link --all --for "Legal" --email legal@client.example
quilzo review links                  # for whom, until when, and whether the draft has changed since
quilzo review unlink ID              # ends it at once
```

The link shows those pages, or every page with `--all`, as the draft was when
it was made, rendered as they would publish: later edits do not reach it, and
the commit it shows is recorded with it. Like a share, its address holds a
random secret shown once, of which the store keeps a digest that is the ID it
is listed, logged and ended by; it lives thirty days at the most (`--until`,
seven days by default); and the public site serves it at `/shared/SECRET/`
with the same headers, asking that it not be indexed, stored or referred
onward. An ended link is the site's own 404. Making one takes what publishing
its pages takes; listing and ending links take what editing them takes. All
three are in the audit log.

What the reviewer sees is the draft, with a plain banner on every page saying
it is a draft, made for them, until when, and that the forms on it do
nothing: the site's own forms are sent nowhere and their fields are disabled.
The page itself is drawn exactly as it would be published, with nothing put
inside it, so the reviewer approves what goes out. After it come a form for a
note on the page as a whole, one for each section, named by its place, kind
and heading, and one to approve the draft or ask for changes. None of it needs a script: each is an ordinary form,
posted to the link's own address with a token made from a key the link was
given, which is checked before anything else the form says is read. A form
posted from another site is refused, and so is one without the token. Notes
and codes are limited per link: thirty notes at once and two a minute after,
three codes at once and six an hour after. A note is plain text of 4,000 characters at the most, shown escaped.

A verdict is confirmed by mail. Choosing "Approve this draft" or "Ask for
changes" mails a code of six digits to the address the link was made for;
the verdict is recorded once the code is typed into the next form, with the
name given, the address masked and as a digest, the time and the commit the
reviewer saw. A code lasts fifteen minutes and takes five tries, and the
store keeps only a digest of it. A site with no mail set up
says on the page that it cannot confirm a verdict and records none; notes
still work.

The notes and verdicts are kept per link, page and section, in
`review-links/ID.json`, beside the links in `review-links.json`; both are
private to the store's account, like every other state file. `quilzo review
status` and the Review screen show each live link, for whom, until when, the
commit it shows and whether the draft has changed since, and every note and
verdict, newest first, saying whether it was confirmed: a note never is,
since anybody holding the link may leave one. A verdict given on a commit the
draft has moved on from says so. In the audit log a reviewer is an outside
reviewer, named by the link, never a user of the store: `review.link.note`,
`review.link.code` and `review.link.verdict`.

An outside reviewer's approval is recorded and does not count toward
`quilzo review require N`, which sets `review.required_approvals`, or toward
`--humans N` with it, which sets `approval.required_humans`. The approvals a
publish needs are from this store's own people, signed over the hash of what they approve; a review link
is how somebody else's view reaches them.

### Translations: drafted, reviewed, and kept current

A site in more than one language keeps each translation as a page of its own
under the language's name, `fr/about`, and records which version of the source
it was made from. When the source changes, the translation is stale, and
`quilzo lang check` says so without anybody having to remember. On the Languages
screen and here a language can be written by its name, `French` or `Français`, or
by its short code.

```bash
quilzo lang init en
quilzo lang add fr
quilzo lang translate about --to fr     # one page, into the draft
quilzo lang translate --all             # every page missing or stale, in every language
quilzo lang review about fr             # a person read it as it is
quilzo lang check                       # missing, stale, waiting for a review, or against the glossary
```

**What drafts a page.** Each sentence a person approved before comes from the
translation memory and is sent nowhere. The rest go to a model through the
site's model gateway and no other way, so a site whose route is a model on its
own machine keeps its text there; with no route, a page the memory covers is
still drafted, and any other is refused. Links, addresses, tags and code are
held back and put back where they were. A sentence whose translation lost one,
or came back with one the source has not got, is left as it was and named; when
no sentence can be used, nothing is written. Fields that are not words (a
layout, an icon, a link) are copied. The draft is never live, and is marked
with what made it: a model, by the name the gateway gives the one that
answered; people's approved words; or both.

**The glossary** keeps names as they are and fixes the translation of a word:

```bash
quilzo lang glossary keep Quilzo
quilzo lang glossary set basket --locale fr --as panier
quilzo lang glossary
```

The model is told it, and every translation is checked against it, whoever
wrote it. The check is of what was dropped: a term the source uses that the
translation of the same field does not. A finding stops the page publishing
until a person who has read it says it is right as it is, with
`--accept-glossary`; a finding that turns up later was not accepted then.

**The reviewer** of a language is a person who reads it:

```bash
quilzo lang reviewer fr lee
```

From then on a new or changed French page publishes only after Lee has
reviewed it, and the review is of its exact content: an edit afterwards is a
page nobody has read. What is already live is left alone. Naming a reviewer
takes the right to grant access; reviewing takes what publishing the page
takes. Neither is ever an agent's. The review is also the page's human review
under Article 50(4) of the EU AI Act when a model wrote any of it, and
reviewing the page on Provenance records both.

**The memory** is the sentences of reviewed pages beside their source, one
translation for each sentence and language, matched exactly. A paragraph whose
sentences do not line up with its source's is left out rather than guessed at.
`quilzo lang memory` lists what it holds, from the pages you may read, and who
approved each; `quilzo lang memory forget` takes sentences out by ID, language
or page. Deleting a page does not, so forget its sentences too when what it
said has to go.

**A translation a person wrote is theirs.** Drafting leaves a page somebody
wrote or changed since it was drafted, unless its review already put its
sentences in the memory; `--replace` drafts over it.

The Languages screen does all of this but `--replace` and the memory: a button
drafts what is missing or stale, a reviewer signs the page they read with their
passkey, and the glossary and the reviewers are set there. An agent drafts with
`translate_page` and finds what needs it with `check_translations`. The
`translator` archetype is one that does those two things and cannot write a page
any other way.

**The words Quilzo says itself** are the few on every site that nobody there
wrote: "Skip to main content", "Choose a time", "(optional)", the days of the
week, what a form says when an answer is missing. On a page in Spanish, French,
German, Italian, Portuguese, Dutch, Polish, Arabic, Hindi, Nepali, Chinese (in
its simplified writing) or Japanese they are in that language. They are part of
the program and were not written by a translator, so have somebody who speaks
the language read a page through once. A sentence there are no certain words
for stays English and is marked as English in the page, as all of them are in
any other language, so a screen reader reads it by English rules. The time of a
place keeps the place's English name.

To say one of them your own way, write it in the page: a part's heading and
the words on its button are fields of the part, a form's questions and thanks
are the form's, and what you write stays as you wrote it.

### Backups

A backup is everything, encrypted, and read back before it is called one:

```
quilzo backup key                         # once: a key shown once, kept nowhere here
export QUILZO_BACKUP_KEY=...              # or QUILZO_BACKUP_KEY_FILE
quilzo backup create site.qzb             # the store and the layouts, read back whole to check
quilzo backup verify site.qzb             # any time, without restoring
quilzo backup restore site.qzb --into /srv/restored
quilzo config set backup.dir /mnt/backups # and the admin makes one a day
```

- **Keep the key somewhere else.** Without it a backup cannot be opened by
  anybody, you included.
- **What is in it:** pages and their history, settings, records, what people
  sent, files, logs, sealed keys (still sealed) and the layouts. Not in it:
  temporary files, and `credentials.key`, which opens connected accounts in a
  store without a keyring. After restoring such a store, people connect their
  accounts again.
- **How it is encrypted:** AES-256-GCM in numbered parts, so one changed, moved
  or missing is refused. A list of every file's fingerprint is checked too.
- **An old backup of a store with encryption on** still needs the keys that store
  had then (`quilzo vault rotate` makes new ones), so keep those as well.
  `quilzo vault rewrap` says when the old key is needed for nothing else.
- **It can be made while Quilzo runs.**
- **It restores into an empty folder,** checks the history there, and becomes the
  store when you move it into place.
- With `backup.dir` set, the newest seven are kept (`backup.keep`).

---

## Signing in

People sign in with a passkey or through their organisation's identity
provider, programs with a token, and a role says what either may do.

**Passkeys**, added through a one-time link (`quilzo auth enrol WHO`), so no
password is ever set. What the store keeps is public keys, and a copy of it lets
nobody sign in as anybody. A sign-in unlike the person's own (impossible travel,
a session copied to another device) gets no session until a passkey confirms it.

**OpenID Connect** against whatever your organisation already runs:
`quilzo oidc configure --issuer ... --client-id ...`, with PKCE. `quilzo oidc check`
talks to the provider and reports what it offers.

**SAML**, for the providers that speak only that:
`quilzo saml add NAME --metadata F --url U`, with a preset for each common console (`quilzo saml
presets`). A response nobody signed is refused. Single sign-on can be required,
with named break-glass accounts.

**SCIM provisioning** from Okta, Entra and others: `quilzo scim token`, then
`quilzo scim map GROUP ROLE` for what each of their groups means here. It signs
nobody in; it decides who exists, and somebody deactivated there is suspended
here at once.

**API tokens**, shown once, each with a scope that can be **narrower than the
person's own**. A token is issued for a job and can do that job only.
`quilzo token stale` finds the ones nobody has used.

**Roles**, from reader to admin, scoped to a path, and a deny wins wherever it
sits.
`quilzo auth explain WHO ACTION` answers *why* somebody can or cannot do a thing,
which is the question that actually gets asked, and it answers it by evaluating
the real policy rather than by describing it.

**Jobs** are the access a kind of work needs: `analyst` (the shield, sign-ins
and the log), `compliance` (the posture, frameworks and evidence), `support`
(the inbox and members' posts), `auditor` (reading the evidence and the log,
always with an end) and `internal-audit`. Internal audit reads the site, the
posture, the log and the shield's state (`quilzo shield status`, the security
API), and changes nothing; meeting transcripts stay with the people they were
promised to, and the Shield and Sign-ins screens are for whoever operates them.

**Guests** are people from outside, for a time: an assessor, a freelance
writer, outside counsel reading a draft.

```bash
quilzo auth grant ana auditor --guest --for 60d
quilzo auth grant fay author --on /blog --guest --for 30d
quilzo auth enrol ana
```

A guest reads, anywhere they are granted to, or drafts content; they never
publish, administer, approve or write in an area, and their access ends by
itself within 90 days, to be renewed by somebody who looks again. They hold
nothing else here: granting a guest a staff role is refused until their guest
access is revoked, and somebody who works here is not made a guest. A guest
does not answer for an agent. The Team screen grants them with *As a guest*
and says until when; `quilzo auth list` and the access review mark them.

**Raised access** is more than you hold, for the hours a change takes,
instead of holding it all year:

```bash
quilzo auth elevate publisher --on /blog --for 2h --why "the launch post"
```

It waits on the list of what waits for a second person, and another
administrator decides it, with `quilzo pending approve` or on the admin's
front page; never the person who asked, even when they are the only
administrator. It is a role, for a person's own credential, 8 hours at most,
counted from the approval, and it ends by itself. The security contact is
told when it is approved (`security.contact`, with mail set up), and the log
says whether they were. A session keeps the access it began with, so sign in
again to use it: Today says so, and counts what is raised for whoever
administers people. `quilzo pending withdraw` takes back a
request still waiting; `quilzo auth list`, the Team screen and the access
review mark what was raised, by which request.

**Cover** is a deputy taking somebody's decisions while they are away:

```bash
quilzo auth cover ivy --by kim --until 2027-01-31 --why "annual leave"
```

The deputy is granted the permissions ivy holds (accept-risk,
approve-exception, sign-board-pack and the like) until the day, 90 days at
most, and never past ivy's own. A role is not covered: what somebody needs to
do their job is granted to them. The deputy is somebody who works here, never
a guest or an agent; each grant ends by itself, and `quilzo auth revoke` ends
one sooner. The log records who covers whom. Cover does not stand in for
somebody named among whose approval of publishing counts: that list is changed
with `quilzo review require`, which takes a second administrator, and `auth
cover` says so when it applies.

Failed authentication is throttled with a soft lockout. The audit log has a
published commitment to every entry so far, so removing one is detectable rather
than merely forbidden.

### Keys for programs

```bash
quilzo token issue nightly --principal ci:docs --role author --on /docs --ttl 24h
quilzo token list
quilzo token revoke ID
quilzo token stale               # the ones nobody has used
```

- **No key kept in a repository.** `quilzo trust add docs --github OWNER/REPO
  --as ci:docs --role author --audience ADDRESS` lets one repository's jobs trade
  their own identity for a Quilzo token that lasts minutes. The audience is this
  store's address, which the job asks for. `--gitlab` and `--issuer` do the same for others.
- **A key bound to one program.** `quilzo token keygen FILE` makes a key pair, and a
  token issued with `--key` works only with a proof made by that key (DPoP). A copy
  of the token alone opens nothing.
- **What is risky needs more.** From another machine, publishing, granting and
  installing take a token bound to a key, or one that lasts an hour or less
  (`token.proof_for_risky`).
- **For an agent that acts for you,** `quilzo token delegate AGENT` lets it do what
  both of you may, and no more.

### Rights over one agent, or in one app

Rights can be given one at a time, on one thing: `run-agents`, `approve`, `manage-agents`
and others. `quilzo auth roles` lists them.

```bash
quilzo auth grant mo approve --on /@agents/helper     # mo decides what helper waits for
quilzo auth grant tess lab-samples/technician         # a role an installed feature declares
```

A feature's own role reaches that feature's records, pages and agents and nothing
else.

### Locked out

Too many wrong tries slow down, and then wait (`auth.throttle.*`).
`quilzo auth unlock WHO` ends the wait for one person. If every administrator's
token is lost, `quilzo auth recover`, on the machine itself, asks for a reason,
makes a new one and says so in the log. While somebody can still sign in it
says who instead; where that is a browser that is gone as well,
`--end-sign-ins` signs it out. A sign-in lasts eight hours at most (`session.max`), and ends
sooner when nobody is using it (`session.idle`).

### Reviewing who has access

Access granted to unblock somebody is never taken back by itself. So an
administrator reviews, every `access.review.every` (ninety days unless the
organisation declares `ac-02_odp.10`, between 30 and 365), the access only
Quilzo holds:

- every grant made by hand, a role in an app counted once;
- what each identity provider group means here, one item however many people
  are in it;
- every long-lived token.

Sessions end within a day, an agent's identity is renewed rather than
reviewed, a grant provisioning made is the identity provider's to review,
and the site's members hold nothing in the admin, so none of those is in
it. Access to other systems is reviewed in whatever reviews those.

```
quilzo access review start               the snapshot: one review open at a time
quilzo access review items               dormant first, then privileged
quilzo access review decide 3 revoke     applied at once
quilzo access review decide 4 keep --why "edits the handbook"
quilzo access review close
```

Or Review who has access on Team, one card and two buttons per item; a
button returns to its card, with what it did or why it was refused. Each
item that is your own says so in both, and waits for another administrator.
With no review open, both say when the last one closed and when the next is
due.

Each item says how and when it was granted, by whom where the store recorded
it (a grant made by hand), until when, and when it was last used: a token's
last use, or the person's last record in the audit log, which is the one
lasting record once sessions are pruned. Only a record of the person doing
something counts, with their identity proved and the act not refused: a
command refused under their name, or a sign-in to their account held by the
lockout, is somebody trying. Nothing for ninety days is dormant, listed first
and proposed for revoke, the same threshold as the posture scan's
`token.stale`. Privileged means administration, the security, compliance or
log areas, or a permission only an administrator otherwise holds.

The rules are the ones that make a review one. The reviewer is a person,
signed in as themselves: a model, a program's token or a name nobody proved
is refused. On People that means signed in with two factors, even in the
grace before two factors are compulsory, since a token pasted into the
sign-in form is how a program would get in; a session with one factor is
told so in place of the buttons. Nobody decides their own access, however
their name is spelled, or a group they are in. Keeping privileged access
needs a reason (Why on Team, `--why` on the command line), which is kept
in the review's file (`access/reviews/ID.json`) and never in the audit log,
where the record says only that one was given; a reason of more than one
word goes in quotes, and words left over after a decision are refused rather
than dropped. There is no "reduce": revoke, then grant the lower role.
Starting, listing, deciding and closing each take an administrator of the
whole store; a publisher or an auditor can do none of them.

A revoke goes through the path that granted the access, at once: the binding
is removed, the token revoked with every session minted from it, the
group's mapping taken off and its grants with it. What it gave is refused
from the next request: a revoked token's next request fails outright, and a
revoked grant leaves the person any other grant they hold, which is an item
of its own. A revoke that would leave nobody able to administer the store is
refused, whoever decided it and whenever.

Closing is refused while anything is undecided, and the refusal names which
of the undecided items are your own. An item whose grant was taken away some
other way since the start does not hold it open; it is counted as gone.
Closing reports grants made since the review started as not reviewed by it,
writes `review.closed` with the counts, and writes evidence for the built-in
quarterly control
`quilzo/AC-2 account review`, which `quilzo assurance report` measures like
any other: one review in a six-month window is unproven, two are covered.
With one administrator there is nobody else to decide their own access, so
the review closes alone, says how much of theirs went unreviewed, and
`approval.alone` counts it; not for a day after another administrator was
removed, when nothing is approved alone, and the refusal says until when. In the same way, a group every administrator is
in (the whole staff mapped to reader, say) is everybody's own and nobody's to
decide: it closes undecided, and `review.closed` counts it as `unreviewable`.

When no review has closed within the period, counted from the last close
or, before the first, from the oldest grant a review would cover (at once
for a grant made before grants were dated), the posture scan reports
`access.review-due`, and drift mails it to the security contact as a
reminder, though it is Medium.

The records are `review.started`, `review.keep`, `review.revoke` and
`review.closed`, beside the record the revoked path writes itself
(`auth.revoke`, `token.revoke`, `scim.unmapped`). A token is named in them as
a `credential`, and the person under `principal`, which the log
pseudonymises.

### When the identity provider says a session is over

A session made by single sign-on is Quilzo's own: the provider vouches once, and
the eight hours after that are local. So when the provider ends somebody's
session, sees their password stolen or disables their account, nothing reaches
the session already open here unless the provider can say so. Its security event
stream (OpenID Shared Signals: CAEP and RISC) is how it says so, and Quilzo
listens at `/sso/signals` on the admin:

```
export QUILZO_SIGNALS_SECRET=...      # the stream client's secret; never stored
quilzo signals connect --provider oidc --client-id quilzo-stream
quilzo signals status
```

The stream is bound to one way of signing in, `oidc` or `saml:NAME`, and the
provider's word reaches only the sessions that provider signed in. Connecting is
the whole opt-in: there is no rule to write, and every event only takes access
away, so one administrator connects it, with the authority to grant access.

The provider pushes to `/sso/signals` at the address its sign-in sends people
back to: the origin of the OIDC redirect URI, or the SAML provider's `--url`.
That address has to be https and one the provider can reach: connecting refuses
plain http and a private address written as a number. The `--issuer` is the
OIDC issuer unless given, and has to be given for SAML.

- **With `--client-id`**, for a provider that publishes a stream API, Quilzo
  asks it for the stream, gives it a push secret it never shows, and asks it to
  verify. The client secret is read from `QUILZO_SIGNALS_SECRET`.
- **With `--jwks URL`**, for a provider whose stream is made in its own console,
  Quilzo prints the push address, the audience, the authorization and the events
  to ask for. The authorization is shown once and kept only as a digest.

Give one or the other. The server reads `QUILZO_SIGNALS_SECRET` too, from its
own environment, to ask for the daily verification below; set it wherever
`quilzo serve` is started, or each day's request fails and the stream is
reported as silent.

| The provider says | Quilzo does |
|---|---|
| session-revoked, sessions-revoked; credential-change (update, revoke, delete) | ends that provider's sessions for them opened before the event was issued |
| credential-compromise, account-credential-change-required | the same; every other session they had open then must confirm it is them; the security contact is told |
| account-disabled, account-purged | suspends them as SCIM does: every token, every app they connected, and a deny over the whole site that passkeys and single sign-on refuse |
| account-enabled | lifts the deny it added, and no other |

What keeps that from being turned against the site:

- Every event is a token signed by the provider's published key, for this
  receiver, carrying one event Quilzo asked for. It is pushed with a bearer
  only the transmitter was given, and Quilzo keeps the bearer's digest.
- Who an event is about is read the way the provider names people at sign-in,
  and has to be somebody the access policy already knows. Anything else is
  counted as unmatched and nothing is done.
- The last person who can grant access is never suspended this way: their
  sessions end and the security contact is told.
- At most twenty people an hour are acted on. Past that the cap is recorded
  once an hour and the security contact is told; an event about anybody else
  is answered 503 with a `Retry-After` of when the hour is up, and is not
  remembered as seen, so the provider sends it again then and it is acted on,
  twenty people an hour. An offboarding larger than that finishes by itself
  while the provider keeps retrying; whoever is told can suspend anybody sooner
  by hand, from the provider's own log of whom it disabled.
- A session opened after an event was issued, give or take two minutes for
  the clocks, is one the provider vouched for since, and the event does not
  reach it; nor does a compromise hold again a session that has confirmed it
  is its person since. The same event sent again, after a restart has
  forgotten it was seen, ends and holds nothing new.
- An account-enabled older than the last event acted on for that person is
  refused, after a restart too, so a replay cannot lift a newer suspension. An
  account-disabled or account-purged older than the last account-enabled acted
  on, or no newer than the last one acted on, is refused the same way, so a
  late retry cannot suspend again somebody the provider has enabled since. Each
  is recorded as `signals.stale`.
- The shield's `signals` feature turns the endpoint off. It answers 503 with
  a time to come back, so a transmitter that retries sends the event again
  later.

Once a day the server asks the provider to verify the stream, and the posture
rule `signals.stream-silent` reports a stream that has not answered for a day: a
stream gone quiet looks the same as one with nothing to say. A stream made by
hand in the provider's console (`--jwks`) cannot be asked, and is reported for
that.

`quilzo signals status` and the Protection > Sign-ins screen say the same
things: whose sign-ins the stream speaks for, when it last answered a
verification and whether it has gone silent, why the last request failed if it
did, whether the provider says the stream is enabled, paused or disabled, the
last event, and how many events were received, acted on, unmatched and
refused, and how many deliveries past the hourly cap were told to wait.

`quilzo signals off` turns the stream off here at once, and anything pushed
after is refused. It asks the provider to delete the stream too, with the client
secret from `QUILZO_SIGNALS_SECRET`; when it cannot, or the stream was made in
the provider's console, it says so, and the stream is deleted there by hand.
Denies it added stay until the account is enabled or a person lifts them.

With the admin on loopback, publish only `/scim/v2/` and `/sso/signals` through
the proxy (`deploy/Caddyfile` has the block, commented out). Each act is in the
audit log as `signals.sessions-ended`, `signals.step-up`, `signals.suspended`,
`signals.restored`, `signals.verified`, `signals.stream-status`,
`signals.stale`, `signals.capped` and, at most once an hour, `signals.refused`. Connecting,
turning off and each day's request are `signals.connected`,
`signals.disconnected` and `signals.verify-asked`, and each message to the
security contact is `signals.told`.

---

## Security and evidence

This part is for whoever answers for the security of the installation. It says
how Quilzo defends itself, what it keeps as evidence, and how somebody else can
check that evidence. [SECURITY.md](../SECURITY.md) lists each promise the program
makes and how to report one that is broken.

### What is held, and by what

- **Nothing in a page runs.** Layouts can show a value, ask and repeat, and
  nothing else. There is no plugin inside the program, and no query language
  over pages. A script on the site is one your people declared and a person
  approved ([scripts](#scripts-your-people-write)).
- **The site and the admin are two programs.** The one the internet reaches
  holds no administrator's key and cannot publish ([the processes](#the-processes)).
- **Every action needs a right,** checked where it happens and not on the
  screen that offers it, for people, programs and agents alike.
- **Every action is recorded,** in a log whose entries are chained, so one taken
  out shows.
- **Extensions** are your own programs, run outside Quilzo in a box, each held to
  the exact file somebody approved (`quilzo ext`).
- **What leaves this computer is named.** `quilzo network` lists every kind of
  outside connection and what it is for, and `network.mode offline` refuses them
  all.
- **Encryption at rest.** `quilzo vault enable` seals what is stored under a key
  you keep, and `quilzo vault rotate` changes it.

### The shield: how Quilzo defends itself

The shield acts by plans decided beforehand, called playbooks: block an address
that is guessing passwords, slow a flood, rest a form or a chatbot, lock the
admin to passkeys, stop publishing, pause an agent, hold back an upload.

```bash
quilzo shield status            # what it is doing now, and what each playbook is set to
quilzo shield lift ID           # end one, from this machine
quilzo shield dry-run           # what the playbooks would have done over the last month
quilzo shield playbook mode NAME act --why "..."    # act, watch or off; a second administrator agrees
```

- **Every protection ends by itself,** and lifting one from this machine always
  works, so it cannot lock you out for good.
- **This machine is never blocked,** nor a network you name with
  `quilzo shield trust add`.
- **Decoys** are keys that open nothing (`quilzo shield decoy add`). Whoever
  tries one has been somewhere they should not be.
- **Sign-ins** unlike the person's own have to be confirmed with a passkey
  (`signin.adaptive`, on to begin with).
- **Flaws in this program.** `quilzo self check` compares this copy with the
  known flaws of the parts it is built from, without the internet.

The Shield screen shows the same, under Activity.

### Checks on how it is set up

`quilzo posture scan`, and the Security screen, look at how this installation is
really set up and say what is weak, why it matters and how to put it right.
`quilzo posture explain RULE` says more about one. A finding you accept has a
reason and an end date, 90 days at most. The admin runs the checks by itself and
mails the address in `security.contact` when something important gets worse.

There is no score out of a hundred. The findings are counted by how serious they
are, beside how many of the checks could be made. (`--json` keeps a `score`, for
programs that read one.)

A setting that makes the installation weaker asks for a reason
(`quilzo config set KEY VALUE --accept-risk "why"`), and most take a second
administrator.

### The log writer, which also signs for the log

`quilzo logd` is a [process](#the-processes) run as an account of its own; the
reference compose in [deploy/](../deploy/README.md) runs it as uid 65533 with no network. The admin and the
site hand it their records over a socket and cannot open the log to rewrite
one, and it computes the chain itself, so they cannot forge a history either.
`quilzo logd status` says whether that separation is in force.

It also holds the key that signs the log's tree heads, with Ed25519 and
ML-DSA-65. On its first start it makes `head.key` (0600, its own)
and `head.pub.json` (0644, the public half) in the directory `--log-dir`
names, and from then on every signature the log's keys make is the writer's:
`quilzo auditlog head`, an agent's or an app's receipt, each round of the
audit stream, an engagement package, `quilzo feature export --sign` and a
registered research plan.

The admin asks over the same socket, and a request for a head names how many
entries it covers and nothing else. The writer computes the root over its own
file and dates the head by its own clock, so an admin that has been taken
over cannot have a head signed over entries the log never held, or backdated.
A feature package's or a research plan's signature is made only under the
contexts this program makes them under, never the head's. The admin checks
every head it is handed against the root it read itself and against
`head.pub.json`, and refuses one that disagrees with either rather than
putting it in a receipt.

Every account that may submit a record could ask for a signature too, and a
record and a signature are not the same trust: the public site submits
records, and a feature package or a research plan the writer signs is taken
as this site's own. `--sign-uid` names the uids that may ask, and
`--sign-gid` the groups an account must connect as; with neither, every
account that may submit may ask. The reference compose runs the
site as the admin's uid, since they share the store and every file in it is
that account's, in a group of its own (65531) with the writer's group
beside it for its records, and the writer signs for the admin's group
(65532) only. A uid of the site's own would take every file in the store
changing hands, and is not done. The group is the one the site connects as,
which it could change to the admin's, being a member of it, by running a
set-group-ID program it made itself; it cannot while it runs with
no-new-privileges, as every Quilzo container in the reference compose does.

The writer signs only with a key that is its own alone: `head.key` owned by
its account, at 0600. A key another account made, or one other accounts can
read, is one somebody else may have kept a copy of, and could sign a head
over any root with; a chown or a chmod cannot take a copy back. So the writer
signs nothing with it, keeps writing the log, and says to move `head.key` and
`head.pub.json` aside together (that `head.pub.json` still checks the heads
the old key signed) and start it again, when it makes a new one. `quilzo logd
status` asks the writer for a head over no entries rather than assuming it
signs, and says when it does not, and why (`writer_signs` and
`writer_refuses` in its `--json`); the audit log screen asks the same on
every visit. With the writer stopped, and the key out of this account's
reach as it is under the reference compose, no head can be made: both say
the heads wait for the writer, and every command that signs says to start
it, never to take its key.

There is no setting. Where the log is the admin's own (in the store, or a
writer running as the same account) the key is beside the log and loaded
there. Heads saved with `auditlog head --save` stay in the
store, in `log-heads.json`. `head.pub.json` is the file to hand whoever
checks a head or a proof bundle: `quilzo auditlog verify-head FILE --keys
head.pub.json`, `quilzo proof verify FILE --keys head.pub.json`. The
audit log screen says when the writer signs the heads, and where that file
is.

`verify-head` checks the head against the log as well, where there is one,
and `quilzo auditlog consistency --head FILE` checks a head kept elsewhere
against the log. `auditlog verify`, `auditlog consistency`, the audit log
screen and posture check the log against every head in `log-heads.json`
too: entries removed from the end of the log leave a shorter chain that
still verifies, so only a head taken while they were there shows they are
gone, and a head saved after they went does not stand in for it.

### Proof bundles: what is in the log, checked without Quilzo

A proof bundle is the records of the log about one thing, each with its
proof of inclusion, and a head they are proved against, signed with the
log's keys. Whoever holds the file and `head.pub.json`, and nothing else, can
check that these are records the log holds, unaltered, without seeing the
rest of the log.

```
quilzo agent receipt RUN -o run.json          # an agent's run
quilzo apps receipt CONNECTION -o app.json     # what an app did through one connection
quilzo memory receipt -o memory.json           # what was forgotten or rewritten about you
quilzo proof publish COMMIT -o publish.json    # every publish of a commit, on any surface
quilzo proof install FEATURE -o install.json   # every install of a feature package
quilzo proof approval HASH -o approval.json    # one approval, by the hash of what was approved
quilzo proof decision COMMIT -o decision.json  # one write to the register, or by its receipt
quilzo proof script NAME -o script.json        # one of the site's scripts: approvals, copies, vendor checks
quilzo proof stamp FILE                        # an RFC 3161 timestamp on its head, by whoever holds it
quilzo proof verify FILE --keys head.pub.json
python3 scripts/verify/verify.py FILE --keys head.pub.json [--tsa-ca CHAIN.pem]
```

- Every kind is the same format, `quilzo-proof/1`, and differs only in
  which records belong: a run's records name the run, a publish's name the
  commit it put live and succeeded, an approval's carry the hash approved,
  a script's name the script.
  The check holds every record to that rule, so a record about something
  else, though it is in the log, is refused.
- `scripts/verify/verify.py` needs Python 3 and the openssl command line,
  and nothing of Quilzo. It recomputes each record's hash as Quilzo writes it,
  the inclusion proof (RFC 9162) and both signatures. ML-DSA-65 needs
  openssl 3.5 or later; with an older one it fails and says so, and
  `--ed25519-only` checks the rest and says the post-quantum half was not
  checked. The openssl a Mac comes with can check neither: install Homebrew's
  (`brew install openssl@3`), which is found by itself, or name another with
  `OPENSSL=/path/to/openssl`.
- Both read a file strictly and by the same rules: a file Go's decoder and
  Python's would read differently is refused by both, as unreadable (a key
  twice, `"Action"` for `action`, a byte that is not UTF-8). The rules are in
  `scripts/verify/README.md`.
- The format is frozen. The files in `scripts/verify/testdata` (bundles of
  every kind, the tampered and forged ones, a receipt from before bundles,
  and files edited by hand for each strict rule) are checked by both
  verifiers in every test run, with the verdict `expected.json` gives each,
  and a change that stops one verifying is a new format.
- Without `--keys` a bundle is checked against the keys it brings, which
  proves only that it agrees with itself; both verifiers say so.
- A bundle made after a witnessed round is proved against the newest head
  the witnesses cosigned, when that head holds every record it carries, and
  carries their cosignatures. `--witness VKEY`, once for each witness the
  person checking relies on, checks them against those keys and never the
  file's; every witness named must have cosigned, or `--quorum N` of them.
  Without `--witness` they are counted and not checked, and both verifiers
  say so.
- `quilzo proof stamp FILE` asks a timestamp authority for an RFC 3161
  token over the bundle's head, as the checkpoint text a witness cosigns,
  and adds it to the file, keeping every field the file had. It needs no
  store, so whoever was handed the bundle can stamp it, and it stamps only a
  bundle that verifies against its own keys. The default authority is a free
  public one with no legal standing; `--tsa URL` names another, and the file
  names each authority by its host alone. `verify.py --tsa-ca CHAIN.pem`,
  with the certificates of the authorities the person checking relies on,
  checks every token with openssl, over this head, and prints the time each
  gives. `quilzo proof verify` counts them and says it does not check them:
  Go's standard library reads no CMS.
- Receipts made before bundles (`quilzo-agent-receipt/1`, `-app-`,
  `-memory-`) still check with both. `quilzo agent verify-receipt` is
  `quilzo proof verify` by its older name.
- What a bundle does not prove: that it holds every record about its
  subject. Leaving one out leaves no mark, except an agent run's steps, which
  number themselves, and there the check names the missing ones (a step
  counts only from a record that belongs and is proved). Nor does its head
  prove when: the head's time is the signer's clock. A witness's cosignature
  does, by the witness's clock, and a timestamp does, by the authority's:
  the head, and every record under it, existed by then.

### Witnesses: a head somebody else holds the log to

A head is signed with this store's key, and whoever holds the key can sign a
second history: one head shown to an auditor, another to everybody else. A
witness is another party, an auditor, a customer, a regulator or one of the
witnesses transparency logs share, that cosigns a head of a log only if it
holds the last head of that log the witness cosigned, and keeps what it
cosigned. A head a witness has cosigned cannot be taken back with this
store's key alone.

```
quilzo auditlog witness vkey                            # the VKEY the witness is given
quilzo auditlog witness add witness.example/w1 https://w1.example W1KEY [W1KEY] [--reach RANGE]
quilzo auditlog witness run
quilzo auditlog witness list
```

- It is the protocol transparency logs use, c2sp.org/tlog-witness, with
  their checkpoints, signed notes and cosignatures: any witness that speaks
  it witnesses a Quilzo log. The log is named `quilzo/audit/` and its key id, and its key is
  the Ed25519 half of the key that signs its heads; every head it signs
  carries the checkpoint signature a witness reads.
- A witness cosigns with Ed25519, which every checker of checkpoints reads,
  or ML-DSA-44, the post-quantum one, or both; a store or a checker relies on
  either or both.
- A round signs a head of the log as it is and sends it to each witness with
  a consistency proof from the size that witness last cosigned. A witness
  that holds another size says which, and the round goes on from there once.
  The cosignatures that verify against the witness's keys are kept, with the
  head, in `log-witnessed.json`, and the head joins `log-heads.json`, so
  `auditlog verify` holds the log to it. Every round is recorded, as
  `auditlog.witnessed`, and one any witness refused exits as blocked.
- The server offers its witnesses a head from its timer, once an hour at
  most and only when the log has grown; `auditlog witness run` does it now.
- A witness refuses a head of the size it cosigned with another root, or a
  larger one without a proof that it holds the one cosigned.
  - Two roots of one size are the log contradicting itself under its own key.
  - A larger head with a wrong proof says nothing about the log: anybody may
    send a log's checkpoints with any proof.
- A witness is reached as an MCP server is: over https, and on the internet
  unless `--reach` names the private range it is on.
- The integrity screen lists each witness's cosignature of each head.

### Evidence for an assessor

Quilzo is built to help with an assessment and is not a certificate. It has no
authorisation, no third-party assessment and no accreditation. What it gives is
evidence read from the running installation, for somebody else to judge.

| Command | What it gives |
|---|---|
| `quilzo posture scan --json` | every check and its result; `quilzo posture frameworks` reads the same checks against NIST SP 800-53, FedRAMP, ISO/IEC 27001, SOC 2, NIST CSF 2.0, HIPAA, GDPR, NIS2, the EU AI Act, NIST AI RMF, ISO/IEC 42001 and OWASP's lists for AI |
| `quilzo compliance controls` | which NIST controls the checks bear on: 59 controls have an automated check |
| `quilzo compliance implementation` | how Quilzo implements each NIST control, and what is left to you |
| `quilzo compliance component` | the same as an OSCAL component definition |
| `quilzo compliance ssp --impact moderate` | a draft system security plan to finish |
| `quilzo compliance ksi` | what Quilzo can show for each FedRAMP 20x indicator |
| `quilzo compliance sbom` | what this program is built from (CycloneDX 1.6): one entry, since it has no third-party code |
| `quilzo compliance crypto` | every algorithm in use, and which hold against a quantum computer |
| `quilzo compliance site`, `acr` | what the law asks of the published site, a draft accessibility statement, and a conformance report |
| `quilzo policy` | your organisation's own values for NIST's parameters, such as how long a session may last. Two administrators change one, and the program then holds to it. |

`quilzo compliance` is on the Security screen too: Frameworks, Controls,
Inventory, Site report, Organisation policy, Integrity and AI evidence.

**The EU AI Act.** Text a model wrote is marked as such in a way programs can
read, and publishing refuses a page with no record of who wrote it
(`quilzo provenance check` says who or what wrote each). A person may publish
one anyway with a reason; an agent may not. `quilzo compliance ai-act`
lists what the Act asks of somebody who uses AI, with what your agents did as
evidence. `iso42001` and `aibom` do the same for ISO/IEC 42001 and as a list of
the models in use.

Article 50(4) asks that readers be told when a model wrote a text about matters
of public interest, unless a person reviewed it and answers for it. Turn on
`compliance.ai_act`, and a page a model wrote publishes only when one of these is
true:

- **Readers are told.** The page's layout prints
  `{{ provenance.disclosure }}`, which says how the page was written.
- **A person reviewed it.** With `quilzo provenance review PAGE --note "..."`, or
  *I reviewed this and take editorial responsibility* on the Provenance screen.
  It takes a person who may publish the page, and never an agent.

A review is of the words as they were read. Change the page, and it is reviewed
again. No reason waives this one. Which pages are of public interest is not
something a program can judge, so every page a model wrote is treated as one.
`quilzo compliance ai-act pages` lists each page: how it was written, whether it
says so, who reviewed it, and whether it would publish. With the setting off,
nothing is refused, and `quilzo posture scan` reports such pages.

**Personal data.** What people send is kept where it can be erased, and
[one command](#personal-data-find-export-erase-a-person) finds, exports and
erases one person everywhere.

**Reporting a flaw.** `security.contact` publishes `/.well-known/security.txt`,
so somebody who finds a flaw in your site knows whom to tell.

### Sending the log to your security team

- `quilzo siem ocsf` (or `cef`, `jsonl`) exports the audit log, with an envelope
  that shows whether anything was changed. People are written as a code unless
  you ask for names, and asking is recorded. `quilzo auditlog export -o FILE`
  writes the whole log as it is stored.
- **As it is written:** set `siem.stream.url`, and the log goes there every
  fifteen seconds while the admin runs, in signed batches that prove nothing is
  missing (OCSF, signed with RFC 9421). `quilzo siem stream status` says how far
  it has got, and `quilzo siem stream key --json` prints the keys to check it
  with. [A Falco plugin](../integrations/falco/README.md) can receive it.
- One act has one name in the log, whichever screen or command did it, so
  `auth.granted` is every grant. A web address is written without its password,
  its query or a webhook's secret path.
- A control that failed is sent as a finding about the control and not as a
  refused request.

### Networks with no internet, and marked information

- **`network.mode offline`** refuses every connection that would leave this
  machine, before anything is sent, and says which feature wanted it.
- **One program and one folder.** There is nothing to install beside it, and one
  folder to back up.
- **FIPS 140-3.** The program uses only Go's own cryptography. It can be built
  with `GOFIPS140=v1.0.0`, which selects the Go Cryptographic Module; the
  module's own certificate is the evidence for it, and not this program.
- **Keys you can hold.** `passkey.require_hardware` takes only passkeys that say
  what device they are on. What a device says of itself is not proved here, so
  pair this with how you buy the keys.
- **Two people.** `quilzo review require 2 --humans 2` means two people, and not
  two programs.
- **Marking.** List your levels in `marking.levels`, lowest first, and
  `marking.banner` shows on every page the program sends. A page marked above it
  does not publish, and there is no way round that.
- **Carrying files across.** `quilzo transfer record` writes what was moved, who
  approved and carried it and why, with a fingerprint of each file. On arrival,
  `quilzo transfer verify` checks both ways, so a file that is there and not on
  the list is found too.

Offline mode holds this program. Another program on the same machine is the
machine's to hold.

---

## The security programme

This part is for a team that has to show how it looks after security: which
risks there are, which controls answer them, what proves that they worked, and
who decided what. Most sites never need it. It is a preview. There is nothing to
switch on: whoever may see it finds its screens under Activity.

Everything in it is kept in one **register**, whose records are written once and
never edited in place. Every decision waits for a person who did not raise it,
and is approved over the hash of exactly what they were shown.

| Under Activity | What it is for | Command |
|---|---|---|
| **Programme** | where each part of the organisation stands, and every decision somebody has to make | `quilzo programme` |
| **Risks** | what could go wrong, how likely and how bad | `quilzo risk` |
| **Exceptions** | leave to go without a control, until a day | `quilzo exception` |
| **Decision record** | what was decided, on whose authority | `quilzo decision` |
| **Metrics** | numbers counted on a schedule, and what leadership accepts of each | `quilzo metric` |
| **Requirements** | what a framework asks for | `quilzo requirement` |
| **Applicability** | which of those apply to you, and why | `quilzo soa` |
| **Control tests** | your controls, and the tests that check them | `quilzo control` |
| **Populations** | what each number is counted out of | `quilzo population` |
| **Register** | every record, its history, and what is kept about people | `quilzo register` |
| **Evidence** | files brought in, sealed by their hash | `quilzo evidence`, `quilzo ingest` |
| **Sources** | the systems that report, and how fresh each is | `quilzo source` |
| **Sign-off** | what waits for you to approve | `quilzo approval` |

[docs/evidence.md](evidence.md) and [docs/sources.md](sources.md) say which files
and which systems can be read.

### Risks, exceptions and decisions

**A risk is raised by its facts:** has it happened, what data does it reach, what
would it stop, can somebody outside set it off, can it be undone. How likely and
how bad it is, from 1 to 5, are worked out from those and from how its controls
stand today, by one rule for all, which the risk's page explains line by line.

```bash
quilzo risk raise R-12 --title "Backups are kept in one place" --seen elsewhere --stops critical
quilzo risk show R-12            # how its numbers come from its facts
quilzo risk accept R-12 --why "a second place is ordered for March"
```

Somebody other than whoever raised it accepts it, and two people when it is bad.
When a control behind it starts to fail, or the acceptance runs out, the risk is
back among the decisions to make.

**An exception ends on its day.** Nothing extends it. One that goes on is a new
one that names the last and says what has changed.

**A decision is written once,** and a wrong one is reversed by another. It says
on whose authority it was made: a board's, with the reference of the minute and
the signed extract, or a power somebody was given, with the decision that gave
it.

**A metric is a count,** "41 of 44", by a question somebody other than its author
approved. Each value is kept with the day and its sources and is never worked out
again. The **appetite** is what leadership accepts of each metric. Two people set
it, and a metric outside it becomes a decision to make.

There is no score and no percentage for the whole. Beside each count is where it
came from, how old the oldest fact is, and how weak the weakest.

### Controls, and what proves them

`quilzo requirement starters` lists the frameworks there are starters for:
ISO/IEC 27001 Annex A, SOC 2, NIST CSF 2.0, NIS2 Article 21(2), DORA and ISO/IEC
42001 Annex A. A starter has each requirement's own number with a line in
Quilzo's words. The standard's text is its publisher's, and is not here.

**A control is mapped to a requirement with one of five relationships,** from
NIST IR 8477 (`quilzo framework relations`). Only *equal* and *superset* satisfy
it. A control that covers part of a requirement says what is left over, and is
not counted as covering it.

**A control test is a question asked of the records,** such as "every leaver's
account was closed within a day". A person or an agent drafts it, somebody else
approves it, and the admin runs it when it is due. `quilzo control explain` says
why a run came out as it did, and `quilzo control replay` does it again from the
same facts. What a test is counted over is a **population**: it names its source,
is compared with a second source where there is one, and keeps the difference as
a number of its own.

**Evidence covers a stretch of time and not a moment.** `quilzo assurance report`,
and Control tests › How they stood over a period, show the days for which there
is nothing to show. A check that could not reach what it looks at covers nothing.
A person says what they did, and for which days, with `quilzo assurance record`.

**A group of companies** is named in `assurance/entities.jsonl` in the store, one
company to a line with its parent (`{"id": "ink", "name": "Ink Press"}`), and
`quilzo entity tree` shows it. A control each company performs is as covered as
the company that is worst at it. A parent's evidence counts for a company only
when the company says so and why (`quilzo entity relies`).

### Handing it to an auditor

```bash
quilzo engagement open audit-27 --firm "Ledger & Co" --auditor "Ana Reyes" \
  --because "SOC 2 for the year" --scope ink --frameworks soc2 \
  --from 2026-01-01 --to 2026-12-31 --until 2027-03-31
quilzo engagement issue audit-27 -o audit-27.json
quilzo engagement check audit-27.json --keys head.pub.json
```

`--scope` is the company it covers, by its name in `entities.jsonl`, so an audit
never opens more than was meant. The file holds the evidence that was agreed on, the line of the log that recorded
each piece, proof that the line is in the log, and a signed commitment to the
whole log. An auditor checks it on their own machine, with no account here. A
date changed afterwards is found. What it cannot prove is that nothing was left
out of the log in the first place, and it says so. A control in scope with
nothing behind it is named in the file.

An auditor can have an account too, which reads and always ends:
`quilzo auth grant ana auditor --guest --for 60d`.

### AI systems, and the decision that one may go live

`quilzo ai` keeps the register of AI systems. It asks the questions the EU AI Act
turns on, works out the category and the duties from the answers, and holds the
decision that a system may go live: for what it may reach now, for a year at
most, and approved by somebody other than whoever asked. An agent changed
afterwards needs a new decision. An agent of another vendor is
[held to its decision](#holding-an-agent-that-runs-elsewhere-to-its-decision) too.

```bash
quilzo ai questions                                  # what is asked
quilzo ai assess --role deployer --here --use art50:talks-to-people   # what the answers give, writing nothing
quilzo ai propose helper --use art50:talks-to-people # ask for an agent here to go live
quilzo ai suspend helper --why "it answered wrongly" # stop it now
```

### If you kept this in files

An older store kept controls, evidence, requirements and mappings in files beside
the store. They are still read. `quilzo register migrate` says what would move
into the register and what a person has to say first, and `--yes` moves it.

### Approvals in the security record

A risk accepted, an exception granted, the board's appetite, a minuted
decision, a test's query: each decision of the security record carries its
approval inside the record, saying who raised it, who agreed, under which
rule, how many of how many eligible, and the hash of exactly what they were
shown. Sign-off in the admin (`/register/approvals`), `quilzo approval`, the
agent interface's `approval_list`, `approval_show` and `approval_policy`, and
`GET /api/v1/approvals` read them.

**Who may approve** is the organisation's separation policy:
`quilzo approval policy` shows it, and `quilzo approval policy set FILE`
declares one, as JSON, at the console; an administrator of the register
declares it in the admin too, on Sign-off's separation policy page
(`/register/approvals/policy`), where one that cannot be applied is refused
with the reason beside the field.
Declaring it is an administrator's either way, because whoever can rewrite
the policy can make themselves the only person it needs, and the audit
entry `approval.policy` carries the hash of the policy declared. Each rule
names a kind of record,
the permission that makes somebody eligible (`accept-risk`,
`approve-exception`, `sign-board-pack`, `publish-external`,
`manage-connectors`, `read-evidence`, `run-crew`, `record-minute`, each
grantable alone with `quilzo auth grant WHO PERMISSION --on
/@compliance/register`), its autonomy level (three, or four for what reaches
outside or cannot be undone, which takes two people), the thresholds above
which a second approver is needed, where that second comes from (the
organisation's executive, its risk function or an outside adviser, named in
the policy whether or not they hold a role here), and how long the approval
counts before it lapses. Until a store declares its own, the default applies:
an impact of four or more, or an exception longer than a quarter, takes two
people. What no policy changes: whoever raised or drafted a decision does not
approve it, no agent approves anything, each person counts once, and a team
of one approves alone only with the decision marked "Approved alone", a
review by somebody else due within the policy's days (thirty by default), and
not for a day after another administrator stopped being one. A review that
has not come by then, and an approval that has lapsed, are posture problems
(`approval.review-overdue`, `approval.lapsed`).

A second approver need hold no role over the register. The head of risk
granted `accept-risk` alone, or an adviser the policy names under `seconds`
whom the access policy grants nothing that decides, opens Sign-off and is
shown the decisions they are eligible for, the ones they approved and the
ones made alone whose review could be theirs, and nothing else of the
register. Signing in still needs the access policy to know them, as every
sign-in does: grant an
outside adviser something narrow, such as `read-evidence` on the register.
A named second signs in as an approver does, with a method that cannot be
phished, or is asked for their passkey first. Sign-off is not in their
menu, which lists what a role reaches; the address is
`/register/approvals`.

**What a passkey signs.** The page shows the decision, what it cites by hash,
what it changes field by field, and beside the button the SHA-256 of all
three. The passkey signs a fresh challenge whose bytes are that hash and a
nonce; the receipt of the write carries the hash under `approved`, and the
audit entries `approval.signed` and `register.put` carry it too. The
evidence (the assertion as the browser sent it, the public key, the site and
the challenge) is kept beside the store under its digest, which is what the
record holds, and `quilzo approval check ID` checks it again with nothing
but those files. The register checks every approval written to it the same
way, whichever surface wrote it, and holds it to the separation policy as
well: an approval put together by hand that names another rule, asks fewer
people than the rule does, or counts a signature from a request that has
lapsed, is refused. Several decisions are approved by one
assertion over the RFC 6962 Merkle root of their hashes in the order shown,
once the approver has opened the spot-checks the batch chose at random
(about the square root of how many); a batch shown again, in any order or
beside other decisions, still asks for the spot-checks an earlier showing
chose and nobody has opened, so the sample cannot be asked for until it
leaves one out. The batch's record holds which were opened and the seconds
spent on each, and every decision it approved says
whether it was a spot-check opened or was approved beside them unopened. Two
people who each approve the same decisions, as one that takes two of them
asks, are each shown the batch with a sample of their own, sign the same
root, and each has a batch record of their own.

**At the console**, an administrator approves, rejects and reviews by typing
back the hash `quilzo approval show ID` gave: `quilzo approval approve ID
--surface HASH`. No passkey can be asked from a terminal, so the record says
the approval was the console's, and the admin shows it as weaker. Over the
agent interface and the API nothing is approved: `approval_approve` answers
an administrator with where the person approves, and refuses anybody else
before that, and a POST to the API's routes is refused. A reader of the
register runs `quilzo approval`, `list`, `show`, `check` and `policy`; every
other line of the command is an administrator's.

**Signing in to decide.** Whoever may approve, accept a risk, publish outside
the organisation or administer signs in with a passkey, or through single
sign-on whose provider said the method cannot be phished: an `amr` of `hwk`,
`phr` or `phrh`, an `acr` named with `quilzo oidc configure
--phishing-resistant-acr`, or a SAML class named with `quilzo saml add
--phishing-resistant-context` or on the Single sign-on screen, whose card for
each provider says when its sign-ins are taken as phishing-resistant. An `amr` of `mfa` alone is two factors and can
be phished, so such a session is asked for the passkey first; somebody with
no passkey here is given one by an administrator's enrolment link
(`quilzo auth enrol WHO`), since no administrator can let such a session
in. The policy's
`phishing_resistant` setting turns this off, and the change is in the audit
log as `approval.policy`; every approval is still a fresh passkey signature.

**One person, one pseudonym.** Approvals name people by the pseudonyms the
register's own subject map holds, the map every surface names its writers
by, so the person who raised a decision on the command line is its raiser
on Sign-off, and the reverse. An older `approvals/people.json`, and the
programme's own `programme/subjects` and `programme/text`, are moved into
the side store the first time the register is opened, each person keeping
the pseudonym the records already hold, and deleted. A person's erasure
(`quilzo register erase`, or Erase a person in the admin) is raised as their
request, entered on their behalf where somebody else enters it, and decided
here like any other decision, by somebody who is neither the person erased
nor, while anybody else may decide it, whoever asked or entered it.

What is not yet built, and said so: the evidence files are not yet sealed
with the store's keyring; and re-deriving a held decision's hash from the
register as it stood before the write is the independent verifier's work,
so `approval check` checks each signature and what it was over, not the
surface again.

### An agent's step is approved over its hash

In its browser an agent stops before a press that sends, pays or deletes. That
is judged by what the press does, in whatever language it is written:
- a button that sends a form, and Enter in one;
- a button or a link that the page says sends or deletes something;
- outside a form, a button that only the page's own script knows the meaning
  of, on any site but yours, when the agent may send to a site that is not
  yours.

A name such as "Pay now" is one more reason to ask. Following a link, a tab,
and opening a part of the page ask nothing.

A step an agent stops to ask a person about (what `ask_first` names, a tool
that writes elsewhere from a run nobody started, or a step the reviewer
stopped) is approved the way a decision of the security record is. What
approving it lets happen is written down: the agent, the action with its
whole input, the instruction it hands on when it hands work to another
agent, and why it waits. The approver's passkey signs the SHA-256 of that,
shown beside the button on the run's page, or the hash is typed back at the
console:

```
quilzo agent approve RUN STEP                  # shows the step and its hash, and approves nothing
quilzo agent approve RUN STEP --surface HASH
quilzo agent decline RUN STEP                  # takes no hash
```

- The run reads back what was approved, kept beside the store under its
  hash, and holds the action it is about to take to it before taking it,
  whether it is waiting in its own process or is taken on later. A step
  that changed after it was shown, an approval of another step, and one
  given by somebody other than the person going on with the run approve
  nothing.
- The step that went ahead carries the hash and its evidence's in the run's
  record, and the audit log has `approval.decided` with both. The evidence
  checks by itself, with nothing but those files.
- Several runs waiting on the same action, asked first, that only reads or
  acts, are let go ahead together on Approvals with one passkey over one
  hash that names each run. Anything that writes, sends, pays, deletes or
  publishes is approved on its own.
- Who may decide does not change: the agent's sponsor, whoever holds approve
  on the agent or on what it changes, and for a risky step somebody other
  than whoever started the run, where there is somebody. The separation
  policy's phishing-resistance applies, and no agent approves.
- A question an agent asks is answered, not approved, and carries no hash:
  `quilzo agent answer RUN STEP NAME=VALUE`.
- `quilzo approvals` gives each step's command with its hash, and `--json`
  gives the hash as `surface`.

### One side effect for one intent

A write can be done and not heard back from: the far side made the post and
the answer was lost, or the process stopped between doing it and writing down
that it had. Told it failed, a model asks for it again. So a run keeps three
things apart:

- **Begun.** Before a step that changes something (a write to the store, a
  tool that writes by the manifest or by its integration, one of the agent
  interface's writes, a hand-off, a hand acting on a page), the run's record
  says it has begun. A run that stops there is continued with that step in
  doubt, never as if it had not been tried. A step that cannot be written down
  first is not done. An approved step's answer is in the same write, so an
  approval is used once: after a crash the run is no longer waiting, and a
  second approval of that step is refused.
- **In doubt.** A write that got no answer (a timeout or a reset after it was
  sent, a 5xx, a 409, an answer that is not one) is kept *in doubt*, not
  failed: the run's page, `quilzo agent trace`, the replay bundle, the audit
  record and a task asked for over A2A say so, and so does the run's outcome.
  The model is told it may have been done. A call that never left (the name
  did not resolve, nothing took the connection) or that the far side refused
  is a failure. A chatbot's run with a step in doubt hands the visitor to a
  person rather than showing its last words.
- **Sent again.** A step asking for exactly what a step in doubt asked for is
  sent as that step was, with its idempotency key. Where the integration says
  it keeps keys, it goes at once, and its answer settles the first step;
  anywhere else a person decides, told why, and that wait is never earned
  away. Payments sent again take up their receipt and are not debited twice.

An integration says it keeps keys with `"keeps_keys": true`, from the far
side's own documentation (`quilzo integrations import FILE --uses A,B
--keeps-keys`); only a REST API that writes, which sends `Idempotency-Key`,
and another agent, which is sent the key as the message's id, can. Nothing
here can find out for itself. A person sends an undelivered write again from
the Integrations screen or with `quilzo integrations undelivered --resend
KEY`: the call the run's record holds, with the key it was first sent with.
To a far side that keeps no keys it goes only once the person says they looked
there and it was not done (`--checked`, or the box beside the button); never
while its run is going on or waits on that very step; and a write that went
with somebody's connected account only by them.

Callers from outside are kept to the same rule:

- **The agent interface:** `quilzo_write` and `quilzo_publish` take an
  `idempotency_key`. Sent again
  within a day with the same key, operation and arguments, it answers as the
  first time did, and nothing is written twice. The same key with other
  arguments is refused as invalid params. A run's own writes through the
  interface carry their step's key, so a repeat of one in doubt goes at once
  and gets the first answer.
- **The content API:** a POST or a PATCH takes an `Idempotency-Key` header, as
  the IETF draft writes it. Sent again with the same key, method, path, query
  and body, it is answered as the first time, with `Idempotent-Replayed: true`.
  The same key with another request is answered 422. PUT and DELETE say what is
  to be there, so they need no key.
- **The Records screen:** a new record's form names itself, so a second click or a
  reload that sends it again saves one record, and says so. The page also stops
  a second click while the first is on its way.

A key is its caller's and is kept for a day. One sent while the first is still
being done waits for it, then gets its answer. An answer saying nothing was
done (a refusal, a 4xx or 5xx) is not kept, so the key may be sent again once
the request is put right. A key whose first request stopped part way, because
the process died, is answered as in doubt: 409 from the content API, and a
refusal marked `in_doubt` at the interface. Under that key it is neither
answered nor done again: somebody looks, and sends it with a new key if it was
not done. When the store is encrypted, the answers kept are sealed with its
keyring.

### Held calls, installs, privileged changes and reviews are approved over their hash too

A call through the MCP gateway that a person approves call by call, an
install waiting for a second person, and a privileged change waiting for a
second administrator are approved the same way: the approver's passkey signs
the hash of what approving lets happen, or the hash is typed back at the
console.

```
quilzo integrations approve ID                 # shows the whole call and its hash
quilzo integrations approve ID --surface HASH
quilzo integrations decline ID                 # takes no hash
quilzo feature approve ID                      # shows the install and its hash
quilzo feature approve ID --surface HASH
quilzo feature decline ID
quilzo pending approve ID                      # shows the change and its hash
quilzo pending approve ID --surface HASH
quilzo pending decline ID
quilzo review approve                          # shows the draft and its hash
quilzo review approve --surface HASH --note "read it"
```

- A held call's hash covers the integration, the tool, the person and the
  app it is for, the whole of its arguments, and what the brand rules found
  in them. The call that comes back is held to that approval before it goes
  through; an approval that does not hold for it is spent, and the call is
  held again. Held calls are read whole and decided on Calls waiting for a
  person (`/integrations/held`), by whoever holds approve over the store.
- An install's hash covers the package by its digest, its card, who asked,
  the records imported with it, and what installing it does to the site as
  it is when the approval is asked for. Make shows that plan, not the one
  the request was made with, and what is installed is exactly that.
- Who may decide does not change: somebody other than the person a call is
  for, or the person who asked for the install. Both are in the audit log as
  `approval.decided` with the hash and the evidence, and the install's own
  record carries the hash.
- A new webhook's secret from an install approved in the admin is shown
  once, on the page that approved it.
- A privileged change's hash covers the change as it is made (the setting
  and value `config --accept-risk` weakens, the grant, the token's
  arguments, the directory the audit log moves to), the sentence the
  approver reads, who asked, why, and whose approvals an approval policy
  would count. People shows it beside "Approve with my passkey", and
  Approvals and `quilzo approvals` list the request with the whole command.
  The request keeps the hash and the evidence; a token, an enrolment link or
  a provisioning token is given only while the approval still holds for the
  request, so one edited after it was approved is not given. A store with
  one administrator still makes their change as they make it, and the record
  says alone.
- An approval towards publishing covers the draft as it is proposed: its
  commit, who wrote it and its message. Review shows the hash beside
  "Approve with my passkey". Publishing, Review and `quilzo review status`
  count only an approval the store recorded for exactly that draft, so one
  written into the proposals file, copied under another name, or given
  before the draft read otherwise counts for nothing. An approval given
  before bound approvals is one of those: give it again.

---

## Run it

This part is for whoever builds the engine, or runs it as a service of their own. **Running
it as a service is not the normal way any more.** The [program for Windows](../README.md)
runs the engine for one person, on their own computer, and offers none of what is here.

### Getting started

Build it from source, as below. [INSTALL](../INSTALL) has the usual `make` targets, and says
how to check a file of a [release](https://github.com/Quilzo/Quilzo/releases/latest) before
you run it.

### From source

You need Go 1.27 or later. There are no dependencies to fetch.

```bash
git clone https://github.com/quilzo/quilzo
cd quilzo
go build -o quilzo ./cmd/quilzo
# or: make build   →  bin/quilzo, stripped and version-stamped (see Makefile)

export PATH="$PWD:$PATH"   # so the `quilzo` commands below just work
mkdir mysite && cd mysite
quilzo init
```

### With Docker

For people who work on the engine. No image is published: this builds one, on
`gcr.io/distroless/static-debian12:nonroot`: the binary, CA
certificates and a passwd entry. No shell, no package manager, no interpreter,
no libc. It runs as nonroot.

```bash
docker build -t quilzo .
docker run -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 -v quilzo:/srv quilzo
```

That is `quilzo start` in a container: open the link it prints. The ports are
published on this machine alone, which is where a passkey works without HTTPS;
[deploy/README.md](../deploy/README.md) is for a server. A model running on
this machine is found from inside the container where Docker gives the
machine a name (`host.docker.internal`, which Docker Desktop does, and
`--add-host host.docker.internal:host-gateway` does on Linux).

Or a site to look at and nothing to sign in to:

```bash
docker build -t quilzo .
docker run --rm -v shop:/srv quilzo --root /srv/store init
docker run --rm -v shop:/srv quilzo --root /srv/store demo
docker run -p 8081:8081 -v shop:/srv \
  quilzo --root /srv/store site --addr 0.0.0.0:8081
```

Then <http://127.0.0.1:8081>. `demo` publishes, so there is nothing else to run.

**One volume, mounted at `/srv` rather than at the store.** `quilzo demo` writes
templates beside the working directory rather than into the store, so a
deployment that keeps only `/srv/store` loses them and `site` exits with `no
template directory at templates`. Both live under `/srv`, so that is what is
kept.

### Getting a token

There is no default password and no default account: nobody is an administrator
until you say so.

```bash
quilzo auth grant you admin                            # "you" is any name
quilzo token issue laptop --principal you --role admin # shown once
export QUILZO_TOKEN=qz_…
```

A token can carry **less** authority than the person holding it and never more:
`--role reader` on an admin's token makes a read-only credential, `--read-only`
refuses every write whatever the role, `--on /blog` scopes it to a path, and
`--ttl 24h` expires it. `quilzo token revoke ID` takes effect on the next use,
not at the next restart.

Whose hands a token is for is recorded when it is issued, never guessed from
its name. The store's first token, for its only administrator, is theirs; after
that, `--person` issues a token as its holder's own, and without it a token is
a program's, which an access review refuses to take a decision from.

### Then either

```bash
quilzo demo                              # a whole example application
# or
quilzo site new "what the site is for" --name "Its name" --install   # a whole site to fill in
# or
quilzo template use sections             # a layout, a theme and sample content
quilzo add index=templates/sections.json -m "first page"
quilzo provenance set index --source humanEdits   # a person wrote it; publishing asks
quilzo publish
```

### And run it

```bash
quilzo auth enrol you                                                 # the link that adds your passkey, once
quilzo serve --addr 127.0.0.1:8080                                    # admin
quilzo site  --addr 127.0.0.1:8081 --base-url http://127.0.0.1:8081   # site
```

Open the link `auth enrol` printed and add your passkey, which signs you in. The
admin is at `http://localhost:8080`, by name, because a browser will not use a
passkey at an address. The token is for the command line: at the admin it is
one factor, and signs in to "Confirm it's you" and no further.

`quilzo help` lists every command, and `quilzo --version` prints the version,
copyright and licence.

Building and installing follows the usual conventions (`make`, `make check`,
`make install prefix=...`, `make dist`), described in [INSTALL](../INSTALL). There
is no `./configure`, because there is nothing to detect.

### Settings

Everything that can be set is on Settings › All settings, with why it is there and
what it costs. On the command line:

```bash
quilzo config list               # every setting, and what it is to begin with
quilzo config explain session.max
quilzo config set session.max 4h
quilzo config unset session.max  # back to how it was to begin with
```

Nothing weaker than the start is set quietly: such a change asks for a reason with
`--accept-risk "why"`, and most wait for a second administrator. Settings are kept
in `config.json` in the store.

### The processes

```
quilzo serve      the admin        loopback, behind your own auth
quilzo site       the website      the thing you point the internet at
quilzo studio     screen recording loopback, on its own
quilzo logd       the log writer   run as an account of its own, when you want one
```

Separate binaries-in-one, separate ports, separate exposure. The public process
holds no administrator's credential, cannot reach a ref and cannot cause a
commit. On Linux it confines itself with Landlock before it opens anything: it
reads the store and writes only its own state, each kept in a directory of its
own (form submissions, boards, members and their records, chatbot handoffs,
analytics, bookings, the newsletter's list, the shield's state, its followers,
the model ledger, webhook deliveries, a temporary directory) and the audit
log's two files. The store's policy, tokens and configuration, and its root,
are out of its reach, and it checks that at start and refuses to run if they
are not. `quilzo site --prepare` makes and
lists those paths, for a service manager that makes the store read-only
(see [deploy/](../deploy/README.md)); run it again after an upgrade that adds one, or
the site starts with that feature off and says which. `--confine=false` runs it
unconfined and says so. A writable content API (`--api --api-writable`) writes
the draft, its objects, refs and `types.json`, which the confined site cannot
reach, so the site refuses to start with one and says to add `--confine=false`,
which takes that reach on; write through the admin otherwise.
It cannot read a submission back: reading the postbag happens in the admin,
behind authentication.

The studio records your screen into the media library. It is a process of its own
because recording needs a script that may capture a screen, and the admin
carries no such script. The admin's policy allows one script, its own, by a nonce
on each response. That script finds a screen by name, keeps a form's unsaved
words for its tab, and sends what the admin's own forms send, to the admin and
nowhere else; every screen works without it.

### Deployment

This is for whoever decides to run the engine on a server all the same, for people who
work on one site together. The program does not offer it, and nothing about it is needed to
[put finished pages online](#put-it-online).

Run the admin on loopback behind whatever you already trust, and the site
process on the interface facing the internet. They share a store directory and
nothing else. [deploy/](../deploy/README.md) has what a stable address needs: a
Caddyfile that renews its own certificate, and a hardened systemd unit for the
public site. The admin is not in the unit on purpose: it holds credentials, so
reach it over an SSH port forward rather than at an address of its own.

```bash
docker build -t quilzo .
docker run --rm -v quilzo:/srv quilzo init
docker run --rm -v quilzo:/srv quilzo demo
docker run -p 8081:8081 -v quilzo:/srv quilzo \
  site --addr 0.0.0.0:8081 --base-url https://example.org
```

The image's store is `/srv/store`, named in its entrypoint, and `quilzo demo`
writes its templates beside it in `/srv`, so mount one volume at `/srv`: a
volume at `/srv/store` alone loses the templates, and `site` then exits with
`no template directory at templates`. The image runs as uid 65532, which a
named volume suits and a host folder must be made writable for.
`deploy/README.md` has the whole stack with Docker Compose: the admin over
HTTPS, the site behind Caddy, and a log writer of its own.

Behind a reverse proxy every connection is the proxy's, so name it in
`network.trusted_proxies` by its own address (the proxy, a cluster's ingress
or load balancers, or a CDN's published ranges), and the address it forwards
in X-Forwarded-For is the visitor's for every limit, the audit log and the
shield. A range believes every machine in it, so name the smallest that holds
only proxies. `site.trusted_proxy` and `admin.trusted_proxy` believe a proxy
on this machine without naming it, and only there: loopback, 127.0.0.0/8 and
::1. The shield counts what such a proxy forwards but does not block on it
alone. A proxy on a private network, a container bridge or carrier-grade NAT
is believed only when it is named, because anything else on that network can
write X-Forwarded-For as well as the proxy can. Each surface says at start,
with the rest of what it prints, when it believes a proxy on this machine.
With either setting on and no proxy named, the first time a machine on the
network forwards an address that is not believed, the site or the admin says
on standard error which machine it was and the command that names it.

The list is the site's and the admin's both, and naming any proxy in it ends
the assumption for both: a proxy on this machine, in front of either, is then
believed only if it is named too. Naming 127.0.0.1 lets any program on this
machine choose its address on the admin as well as the site, so for Caddy on
this machine in front of the site, turn on `site.trusted_proxy` and name
nothing.

Being named is being believed about somebody else, and nothing more: a
request a proxy sends without X-Forwarded-For is the proxy's, and is counted,
limited and blocked like anybody's. The shield never blocks this machine
itself, or a network added with `quilzo shield trust add`; a machine on a
private network is blocked like any other. A load balancer that does not say
who it carries makes every visitor its address, so add it with
`quilzo shield trust add`, or a block on one visitor is a block on all of
them. The same holds for a container's published port: Docker's own proxy
hands the container a connection from this machine as one from the bridge
gateway, such as 172.17.0.1, so a browser on the host is that address and can
be blocked like any other. A trusted network is a /8 at the widest, or a /16
of IPv6 (the unique-local fc00::/7 and link-local fe80::/10 ranges can be
declared whole), the security contact is told of each one added or removed,
and one wider than a /16 (a /48 of IPv6) is a finding in the posture scan
until it is narrowed or accepted there. `quilzo shield lift ID`, on this machine, ends any block.

### What an installation is for, and the public instance

An installation says what it is for, and runs what that uses:

| Solution | What it uses of the features that can be switched off | Ready-made packages |
|---|---|---|
| `websites` | payments and commerce, social posting to the fediverse, experiments, personalisation, member boards, the scripts the site's people write | a blog, events |
| `agents` | browser hands, the desktop portal | a first pair of agents, which comes with it |
| `security` (a preview) | none of them | |

`quilzo init` asks at a terminal, and takes `--solution websites,agents`
from a script; the starting screen asks an administrator until somebody has
answered. `quilzo solution on NAME` and `off NAME --reason WHY` change it
afterwards, as the What runs here screen and `POST /api/v1/profile/solutions`
do. `quilzo solution show NAME` and the screen say exactly which features a
switch would start and stop before anything changes. A store nobody has said
it of runs every feature. The first time somebody says what it is for, what
they do not name is switched off, so name all of it:
`quilzo solution on websites agents`.

A switch is one decision: one entry in the audit log naming what it changed
and asked for, and one signed manifest. The ready-made packages asked for
with it (`--packages blog,events`, or `none`) are then installed as any
package is, each with its own approval; what would stop one is found before
anything is written. Switching a solution off removes nothing, and what it
brought stays until `quilzo feature remove` takes it out. The last solution
is not switched off, because an installation with none runs everything:
`quilzo profile apply standard --reason WHY` asks for that by name.

A security install is the security solution alone: `quilzo init --profile
security`, or `quilzo profile apply security --reason WHY` for a store
already in use.

A feature that is off is refused where it is reached: its commands before
they run, its admin screens and site addresses with 404 in front of the
routers, its operations at the agent interface, and an agent run asking for
a browser. The menu leaves its screens out. `quilzo profile enable FEATURE
--reason WHY` switches one on whatever the solutions use, and `disable` off,
each recorded with who and why. Such a decision stands when the solutions
change, and the switch says which ones it left alone; `quilzo profile apply`
starts again without them.

The state is written as a feature manifest, signed with the log's head keys
under its own context, and `quilzo compliance component` (and the Controls
screen's download) attaches it to CM-7, least functionality, in Quilzo's own
OSCAL component: the manifest's digest, the key, the solutions, and each
feature that is off. `quilzo profile manifest` hands the manifest out and `quilzo profile
verify FILE --keys head.pub.json` checks it anywhere. A manifest edited by
hand does not verify and is not attached, and nor is one that no longer says
what runs: the gates read `profile.json`, and when that file is changed or
removed outside these commands the manifest is left off CM-7 and every
surface that shows it says so.

The internal instance never faces the internet: the admin says at start when
it listens on every interface or on a public address. The public faces are
served by another process, on a host of its own:

```
quilzo init --profile public --pin head.pub.json   make the public instance, pinned to one key
quilzo serve --profile public                       serve it: the page, the head feed, security.txt
```

It holds no admin, no register and no secret. Its configuration is the
internal instance's published head keys and nothing else, it refuses to
start on a directory that holds any file but its own (tokens, a vault,
sealed credentials, a signing key, a policy, a ref, or anything else a
store keeps), it runs offline, so it opens no connection
off its host, and the admin, the site and `init --admin` refuse its
directory. It is sent its content one way: the internal instance signs a
`marking/transfer` manifest of the projection with its head keys and posts
it to the public instance's intake (`quilzo public target https://HOST`), or
writes it to a directory for a person or a one-way link to carry
(`quilzo public target /DIR`, then `quilzo public import DIR` on the public
host). The public instance takes a transfer only when the pinned key signed
it, only the three files of the projection (`attestations.json`,
`heads.json` and `security.txt`), bounded in files and bytes before anything
is read, each parsed and checked before any is served, never one older
than what it serves, and never one whose head feed takes back a head it
has published: a newer feed may add heads, and may not commit to fewer
entries than the newest head served nor give a published size another root. The page is drawn by its own code from typed data, so a
transfer carries no markup and no script.

The page shows attestations only: the reports and certificates held, the
period each covers, the auditor or certification body, how to obtain it, the
policies in force, and the newest signed head of the record, with every head
sent so far at `/heads.json`. It shows no operational figure: the file it is
drawn from has no field for one, refuses a field it does not know, and
refuses a percentage or a count of controls written into a description.
"Compliant" is refused wherever no attestation backs it, and "certified"
wherever no certificate in force does (internal/brand's attestation rules).
`quilzo attest set FILE` keeps the file as the draft; `quilzo attest publish
--reason WHY` proposes it, and a second administrator approves it on Team
or with `quilzo pending approve ID` before anything is sent. An approval
sends only the draft that was proposed; a store with one administrator
publishes alone, and the record says so. `quilzo public send` sends what was
published again with a fresh head. The What runs here and Public instance
screens, the agent interface's `profile_status` and `public_status`, and
`/api/v1/profile` (with `/solutions`, `/apply` and `/features/NAME`),
`/api/v1/attestations` (with `/publish`), `/api/v1/public/target` and
`/api/v1/public/send` do the same as the command line; the agent interface
reads, and changes nothing. Reading any of it takes the viewer's role in the
compliance area, and changing it an administrator of the store. A `PUT` of
the draft or of the target names the version it replaces with `If-Match`, as
every write of the API does.

What is verified, and what is not. The tests run an internal instance and a
public instance as two servers on one machine, posting and carrying
transfers between them; they do not run two hosts, a firewall or a data
diode between them, and the deploy directory has no unit for the public
instance yet. The attestations are a file a person writes;
nothing fills it in from the register yet.

---

## Every feature, and where it is

What you can do, the screen that does it, and the command. A dash means there is
none: `quilzo help` lists every command with its options.

### Your site and your app

| To | Screen | Command |
|---|---|---|
| start Quilzo, or make a store | Get started | `quilzo start`, `quilzo init` |
| make and change things by asking | Assistant | `quilzo assist` |
| build a whole site or app from a sentence, or bring one in | Assistant, Make | `quilzo site new`, `quilzo site import` |
| teach how work is done, and what must never happen | Skills and rules | `quilzo skill`, `quilzo rule` |
| change what is on a page by pressing it | Change a page | `quilzo section` |
| write and move pages | Pages, Sections | `quilzo add`, `quilzo section`, `quilzo move` |
| draw one page with one layout | - | `quilzo render` |
| choose the look | Design | `quilzo theme`, `quilzo template` |
| keep things of a kind, and say which fields they have | Records, Types | `quilzo records`, `quilzo type` |
| say which records a page shows | Listings | `quilzo listing` |
| keep menus and tags | Structure | `quilzo menu`, `quilzo terms` |
| add pictures, video and files | Media | `quilzo media`, `quilzo rights` |
| record your screen into the library | - | `quilzo studio` |
| ask people something | Forms | `quilzo form` |
| take bookings | Bookings | `quilzo booking` |
| write to whoever booked or bought | Letters | `quilzo letters` |
| ask how it was, and answer | Reviews | `quilzo reviews` |
| list what is on | Records | `quilzo events` |
| keep a blog | Records | `quilzo blog` |
| send a newsletter | Newsletter | `quilzo newsletter` |
| sell | Payments | `quilzo pay`, `quilzo brand` |
| have it in several languages | Languages | `quilzo lang` |
| give people accounts | Members | `quilzo member` |
| let them keep things, by rules | App data | `quilzo memberdata` |
| let members write to each other | Boards | `quilzo board` |
| tell their phones something | Newsletter | `quilzo app push` |
| answer visitors with a chatbot | Chatbots | `quilzo assistant` |
| answer them yourself | Inbox | `quilzo inbox` |
| run scripts of your own | Scripts | `quilzo site scripts` |
| say who and where you are, and be found | Get found | `quilzo business` |
| know what to do next | Today | `quilzo next` |
| have a link and a code for each poster and card, and see what each brought | Links | `quilzo go` |
| see what is read, and test two versions | Analytics, Experiments | `quilzo analytics`, `quilzo experiment` |
| show a page differently by language or device | Personalisation | `quilzo personalise` |
| look at an example | - | `quilzo demo` |

### Publishing, and working together

| To | Screen | Command |
|---|---|---|
| publish, or go back | Publishing, History | `quilzo publish`, `quilzo rollback` |
| see what changed | Publishing, History | `quilzo diff`, `quilzo log` |
| put the finished pages in your own Cloudflare account | Put it online | `quilzo online` looks, and asks you there |
| publish later | Publishing | `quilzo schedule` |
| try it somewhere first | Publishing | `quilzo env` |
| have somebody else agree first | Review | `quilzo review` |
| show a draft to somebody outside | Pages, Review | `quilzo share`, `quilzo review link` |
| leave notes, and say who is working on what | Notes | `quilzo note`, `quilzo lock` |
| say a page is still right | Pages | `quilzo checked` |
| check that everybody can use it | Publishing | `quilzo a11y` |
| see who or what wrote each page | Provenance | `quilzo provenance` |
| find links, and send old addresses on | Analytics | `quilzo links`, `quilzo redirect` |
| find anything | Find | `quilzo find` |
| take it all out, or bring it in | Transfer | `quilzo export`, `quilzo import` |
| keep a copy of everything, and open it on any computer | Transfer | `quilzo backup`, `quilzo start --from` |
| put a copy on the permanent web | Permanent web | `quilzo ipfs` |
| be followed from the fediverse | All settings | `quilzo fediverse` |
| copy from another Quilzo | - | `quilzo peer` |
| prove when you published | - | `quilzo timestamp` |
| add a ready-made part, or share yours | Make | `quilzo feature` |

### Jobs, agents and services

| To | Screen | Command |
|---|---|---|
| have work done without you | Jobs | `quilzo agent` |
| see what agents did, and what it cost | Jobs, Approvals | `quilzo agents`, `quilzo agent runs`, `quilzo agent cost` |
| let a waiting step go ahead | Approvals | `quilzo approvals`, `quilzo agent approve` |
| test an agent | Jobs | `quilzo eval` |
| ask typed questions, with a person where it is not sure | Decisions | `quilzo decide` |
| research with real numbers and real sources | Research | `quilzo research` |
| search for a better program | - | `quilzo evolve` |
| write the minutes of a meeting | Meetings | `quilzo meeting` |
| see and change what agents remember | Memory | `quilzo memory` |
| let an agent browse, or use a desktop | Jobs | `quilzo browser`, `quilzo cell`, `quilzo desktop` |
| let an agent pay, within limits | - | `quilzo spend` |
| connect a service with your own account | Connections | `quilzo connect` |
| connect a service of your own | Integrations | `quilzo integrations` |
| tell another system what happened | Integrations | `quilzo webhook` |
| choose which model answers, and what it may cost | Models | `quilzo gateway` |
| let your own assistant work here | Connected apps | `quilzo mcp`, `quilzo apps` |
| run a program of yours in a box | - | `quilzo ext` |

### Who may do what, and how safe it is

| To | Screen | Command |
|---|---|---|
| say who may do what | Team, Access | `quilzo auth`, `quilzo access` |
| sign in with your organisation's account | Single sign-on | `quilzo oidc`, `quilzo saml` |
| have people added and removed by it | Provisioning | `quilzo scim`, `quilzo signals` |
| give a program a key | Team | `quilzo token`, `quilzo trust` |
| agree to a change that needs two people | Approvals | `quilzo pending` |
| look back at everything that was done | Audit log | `quilzo auditlog`, `quilzo siem` |
| prove one thing that was done | Audit log | `quilzo proof` |
| have the log kept by another account | Audit log | `quilzo logd` |
| see what is weak in how it is set up | Security | `quilzo posture` |
| see and lift what the shield does | Shield | `quilzo shield` |
| see where people sign in from | Sign-ins | `quilzo geo` |
| check this copy for known flaws | Security | `quilzo self` |
| check your own layouts and programs | Security | `quilzo scan`, `quilzo audit`, `quilzo csp` |
| encrypt what is stored, and keep keys | - | `quilzo vault`, `quilzo secret` |
| read everything back and check it | Security | `quilzo verify` |
| back up, and restore | - | `quilzo backup` |
| find, export or erase one person | - | `quilzo person` |
| gather evidence for an assessor | Security | `quilzo compliance`, `quilzo policy` |
| run without the internet, and with marked information | - | `quilzo network`, `quilzo marking`, `quilzo transfer` |
| change a setting | All settings | `quilzo config` |
| say which mail server letters go out by | Mail | `quilzo mail` |
| choose what this installation runs | What runs here | `quilzo solution`, `quilzo profile` |
| show the public what you hold | Public instance | `quilzo attest`, `quilzo public` |
| run the admin and the site by themselves | - | `quilzo serve`, `quilzo site` |
| see which version this is | - | `quilzo version` |

The screens and commands of a security programme are in
[a table of their own](#the-security-programme).

---

## For developers

### Three ways in, and the same rules in all of them

- **The browser:** the admin, for people.
- **The command line:** everything the admin does, and more. Every command takes
  `--json`, and says how it ended: 0 done, 1 failed, 2 used wrongly, 3 refused by
  a check, 4 not found, 5 something it needs is missing.
- **MCP:** for assistants and agents, `quilzo mcp` or over HTTP. It covers
  whatever reads or writes content, and nothing that changes who may do what,
  which programs run or what the keys are.

A test reads the source and fails when one of the three lacks something the
others have, unless a reason is written beside it. So a rule cannot hold in one
and be missing in another.

### The content API

`quilzo site --api` serves pages and records as JSON at `/api/v1`, to read.
`--api-writable --confine=false` lets a program write to the draft; each write
says which version it changes (`If-Match`), so nothing is written over unseen.
It describes itself at `/api/v1/openapi.json`, and the API playground screen
tries it against your own store. A `POST` can carry an `Idempotency-Key`, and is
then done once however often it is sent.

### The model gateway for programs you write

With `models.remote` on, the admin answers at `/v1` in the shapes most model
libraries speak. Your program uses a Quilzo token as its key. The provider's key
stays here, personal data is masked, and each call is counted against a budget.

```bash
quilzo gateway route add local --url http://127.0.0.1:11434/v1 --model MODEL
quilzo config set models.remote true --accept-risk "our own programs use the gateway"
quilzo agent connect support --kind task > support.env
```

`support.env` holds the settings those libraries read by themselves. Every call
made with it is that agent's, under its declaration and its budget.

### Programs in a box

`quilzo agent program NAME -- COMMAND` lets a program of your own decide what a
job does next, in a box with no network of its own. It reaches Quilzo, a model
and the hosts it declared only through what is handed in, and every step is
checked as a model's is. `quilzo agent backends` says what can run the box here.
It needs Linux.

### Features as packages

A feature is one file: the types, records, forms, pages, chatbots and jobs a
piece of work needs. Pages it brings go to the draft.

```bash
quilzo feature example > feature.json
quilzo feature check feature.json        # what it would store, collect, show and send
quilzo feature install feature.json
quilzo feature rollback NAME             # back to the version before
quilzo feature remove NAME               # and it is gone, with what it made
```

- **From a sentence or a spreadsheet:** `quilzo feature draft "…"`, or
  `quilzo feature from FILE.csv`, which writes the package and its rows; install
  them together with `--rows`. An Excel workbook is read as well.
- **From what you made by hand:** `quilzo feature capture`.
- **For somebody else:** `quilzo feature export NAME --sign` signs it with the
  log's keys, and `quilzo feature install FILE --keys head.pub.json` checks them.
- **The whole site** can be a package too, with its name and its look. It takes over
  a site somebody set up by hand only with `--take-site`.
- **From a repository,** when a change is merged, with no key kept there
  ([keys for programs](#keys-for-programs)).

A package that touches personal data, takes a public form, sends anything
outside or lets an agent act alone needs a second administrator.

### A codec for pictures of a screen

`internal/screen` packs pictures of a screen with nothing lost, and
`internal/annotate` keeps a mark on what it was drawn on as the picture scrolls.
`quilzo screen cost` and `quilzo annotate follow` show what each does. No other
part of Quilzo uses them.

### How your content is stored

Each object is stored under the SHA-256 of its bytes. A page is an object, a set
of pages is one too, and a commit names a set and the commit before it.
Publishing points one name at one commit. So going back is as quick as going
forward, a page's `ETag` is its fingerprint, and reading a page is opening a
file: there is no database and no query to attack.

### No third-party code

`go.mod` has no `require` block, and the build fails if one appears. The store,
the layout language, the sign-in protocols and the encodings are written here on
Go's standard library. What this costs is code to look after; what it buys is
that nobody else's release is inside yours. The typeface, the icons and the
public data sets it carries are in [NOTICE](../NOTICE).

### Tests

`make check` runs them all; [CONTRIBUTING.md](../CONTRIBUTING.md) says which to
run for a change. Many of them read the source rather than run it, and fail on
something left out: a command that does not say what right it needs, a screen
with no way to reach it, a write that skips a check, a link that leads nowhere.
Others hold this manual to the program: its commands and their options, its
settings, its screens, its files and its links. Readers of files from outside
are fuzzed.

### What it does not do

- It brings no model. You connect one, and pay for it where it is not your own.
- It has no plugins that run inside it, and no marketplace.
- It has no shopping basket, and holds no card numbers.
- It does not send your mail itself: a [mail service of yours](#the-mail-your-site-sends) does.
- An app for a phone is the site, installed from the browser, or an Android
  package you build with the store's tools. It makes no app for Apple's store.
- Two people cannot type in the same paragraph at the same time and watch each
  other's cursor.
- There is no version 1.0 yet and no commercial support, and fixes go into the next
  release and not into older ones.

### Contributing

Quilzo wants maintainers and not only patches. [GOVERNANCE.md](../GOVERNANCE.md)
says how to become one, and [CONTRIBUTING.md](../CONTRIBUTING.md) how to go from
a clone to a running site in two minutes. Security reports go through
[SECURITY.md](../SECURITY.md), privately. Contributions are made under the same
licence with a sign-off (`git commit -s`), and the copyright stays with you.

### Licence

[Apache License 2.0](../LICENSE). [NOTICE](../NOTICE) lists the third-party
material it carries.
