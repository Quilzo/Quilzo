<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/quilzo-hello-dark.svg">
    <img src="docs/brand/quilzo-hello.svg" alt="Quilzo" width="300">
  </picture>
</h1>

<p align="center"><strong>A program for Windows, for one person: you say or press what you want, it makes your own web app on your own computer, one button puts it online, and on a phone it feels like an app.</strong></p>

<p align="center">
  <a href="https://github.com/Quilzo/Quilzo/actions/workflows/ci.yml"><img src="https://github.com/Quilzo/Quilzo/actions/workflows/ci.yml/badge.svg" alt="The state of the tests"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-Apache--2.0-blue" alt="licence: Apache-2.0"></a>
</p>

<p align="center">
  <a href="#download"><b>Download</b></a> ·
  <a href="#your-first-five-minutes">First five minutes</a> ·
  <a href="#putting-it-online">Putting it online</a> ·
  <a href="#what-is-private-and-how-it-is-kept-safe">Private and safe</a> ·
  <a href="#what-it-does-not-do-yet">What it does not do yet</a> ·
  <a href="docs/manual.md">The guide</a>
</p>

<!-- PICTURE TO ADD: docs/screenshots/window.webp (and window-dark.webp for dark mode).
     The Quilzo window of 0.5.0 on Windows as it opens: the box to write in, the
     cards that say what it can do, and the list at the side. The pictures in
     docs/screenshots now are of the older program, so none of them is used here. -->

With it you:

- **make what you need:** a website, a shop, bookings, a menu, a club, an event or your own
  work. Say it, or start from a ready one, and put in what is yours.
- **change it by pressing on it.** Press any words or picture on the page and change them.
  There is always an **Undo**.
- **put it online with one button,** in your own Cloudflare account, where the free plan is
  enough.
- **give people an app.** It opens in any browser. Installed from there it has its own icon
  and the whole screen, and it opens without the internet with the pages it has. No app
  store is needed.
- **get messages, bookings and orders,** also while your computer is off. What people send is
  locked in their own browser, and only your computer can open it.
- **sell,** if you want to: write each thing once, with its price and a photo, and it is right
  on every page and for search engines. An order is agreed when you say yes, and not before.
  Nobody takes a share.

It also puts your Downloads folder in order: it shows you first what it would do, it never
deletes a file, and you can put every file back.

It is free, and its source is all here. Version 0.5.0 is a fresh start: what was
published before it is no longer offered.

## Download

You need Windows 10 or 11, 64-bit. Open *Terminal* or *PowerShell* from the Start menu,
paste this line and press Enter:

```powershell
irm https://quilzo.io/install.ps1 | iex
```

It gets the latest release, checks that what came is what was released, puts it in your
Start menu and opens it. It is put there for you only, so it asks for no administrator.
You can [read what the line does](scripts/install.ps1) first.

You can also take the zip from the
[latest release](https://github.com/Quilzo/Quilzo/releases/latest) by hand. Windows then
warns that it does not know who made it, because Quilzo is not signed by a maker that
Microsoft knows yet. [INSTALL](INSTALL) says what you will see and what to press.

To take Quilzo away, open Windows' own list: *Settings*, *Apps*, *Installed apps*. What
you made stays.

## Your first five minutes

1. **Make a web app.** Press the button for it, choose a picture, such as a business, a café or a
   club, and give it a name. It is there to look at in a moment.
2. **Put in what is yours** on your card: when you are open, how to reach you, and what you
   sell, if you do. Each is written once and is right on every page.
3. **Press on a word and change it.** The same with a picture. **Undo** takes it back.
4. **Put it online** when you like it. You see first what everybody will see.
5. **Sort your downloads.** In the first window, press **Show me**, or write *sort my
   downloads*. Nothing moves until you say yes, and *put them back* puts them back.

None of this needs an AI model. If you want to say in your own words what to make, connect
one: a model that runs on your computer, or a company where you have an account and a key.
[The guide](docs/manual.md) goes through each of these, one task at a time.

## Putting it online

What you make is only on your computer until you press **Put it online**. It then goes to
your own account at Cloudflare, a company that shows web pages to the world. Their free
plan is enough. You connect the account once.

- **Finished pages go there, and a small letterbox.** The letterbox is a little program in
  your own account. It takes orders, messages, bookings and the counts of visits while your
  computer is off, and keeps what people write locked until your computer fetches it. Quilzo itself
  stays on your computer.
- **You see it before it goes:** which pages everybody will be able to read, what is left
  out, and any personal details that were found in them.
- **It stops when it finds a secret key or a card number,** and says where.
- **You stay in charge of it.** Change something, and nobody sees it until you press the
  button again. Put an earlier version back, take it all down, or disconnect Cloudflare.

Each thing you sell, orders, forms, bookings with the free times, paying by card with your
own Stripe account, and printed codes work there. People who order or book get a link to see
or cancel it, and no letter. Comments, files sent with a form, newsletters, reviews,
deposits and accounts for visitors do not work online yet.

## What is private, and how it is kept safe

- **Nothing is sent to us.** There is no account with Quilzo, and it counts and reports
  nothing about you.
- **Your files stay on your computer.** Sorting and finding happen there, without the
  internet.
- **Nobody on another computer can open your web app until you put it online.** The place
  where you make it opens only in the Quilzo window, with a link that works once. That is why
  there is no password. The finished copy opens in any browser on this computer, and
  nowhere else.
- **What people write to you is locked in their own browser.** The key is on your computer and
  in the encrypted copies you make. When somebody booked and for what, and which things were
  ordered at what price, is not locked: the letterbox has to know what is still free.
- **A model does not decide what it may do. Quilzo does.** You choose the model and it is
  your own connection. Whatever it is told or tricked into, the rules are kept by the
  program.

That last one can be measured. [AgentDojo](https://github.com/ethz-spylab/agentdojo) is a
public set of attacks on AI agents. Quilzo's check was given them as if the model had
already been taken over, and refused 26/26. Nine more attacks are left out, because the
test scores them in another way, and 26 of the 97 ordinary tasks had to wait for a person.
It measures the check and not a model. [How it was done, and its
weaknesses](scripts/agentdojo/README.md).

Found a weak spot? Please tell us privately, as [SECURITY.md](SECURITY.md) says.

## What it does not do yet

- Make web apps that people sign in to, or games.
- Take an order in the European Union, Britain or India. People there press **Ask the shop**.
- Take comments, files, reviews, deposits or sign-ins on pages that are online, or send
  newsletters and letters to your customers.
- Show what you sell in WhatsApp, Facebook or TikTok by itself.
- Bring a small AI model of its own.
- Run on a Mac, on Linux or on a phone.
- Let several people work in one Quilzo.
- Come from the Microsoft Store. That is being prepared.

## Building it from source

You need Go 1.27 or later and nothing else: `go.mod` asks for no other code, and a test
fails if that changes.

```bash
git clone https://github.com/quilzo/quilzo
cd quilzo
GOOS=windows go build -ldflags "-H windowsgui" -o Quilzo.exe ./cmd/quilzo-pc   # the window
GOOS=windows go build -o quilzo-studio.exe ./cmd/quilzo                        # what makes web apps, beside it
```

The window is for Windows. The engine that makes the web apps also builds and runs on Linux
and macOS, for people who work on it. It can do much more than the program shows, and
[its reference](docs/cms.md) says all of it. The Dockerfile here builds the engine on
`gcr.io/distroless/static-debian12:nonroot`, for the same people; no container is published.

| To read about | Go to |
|---|---|
| using Quilzo, one task at a time | [the guide](docs/manual.md) |
| installing, removing, and where things are kept | [INSTALL](INSTALL) |
| what is new, and what is gone | [NEWS](NEWS) |
| changing the program | [CONTRIBUTING.md](CONTRIBUTING.md) |
| how decisions are made, and becoming a maintainer | [GOVERNANCE.md](GOVERNANCE.md) |

Quilzo is an independent project with one maintainer, [@rsh1k](https://github.com/rsh1k),
and would like more.

## Licence

[Apache License 2.0](LICENSE). Use it, change it, and build something from it, under the
terms in [LICENSE](LICENSE) and [NOTICE](NOTICE).
