# The Quilzo manual

How to use Quilzo on your own computer, one task at a time. You do not have to
read it from the top.

Words in **bold** are words you will see on the screen.

- [Install it](#install-it)
- [The window and the chat](#the-window-and-the-chat)
- [Sort my downloads](#sort-my-downloads)
- [Make a web app](#make-a-web-app)
- [Change it](#change-it)
- [Pictures](#pictures)
- [Earlier versions](#earlier-versions)
- [Connect Cloudflare](#connect-cloudflare)
- [Put it online](#put-it-online)
- [Put an earlier one back](#put-an-earlier-one-back)
- [Take it down](#take-it-down)
- [Messages](#messages)
- [Bookings](#bookings)
- [Orders](#orders)
- [Visitors](#visitors)
- [Payments](#payments)
- [What is locked, and what waits](#what-is-locked-and-what-waits)
- [Connect a model](#connect-a-model)
- [Commands and Claude](#commands-and-claude)
- [Back up, and move to a new computer](#back-up-and-move-to-a-new-computer)
- [When a computer breaks or is stolen](#when-a-computer-breaks-or-is-stolen)
- [Remove Quilzo](#remove-quilzo)
- [When something goes wrong](#when-something-goes-wrong)

## Install it

You need Windows 10 or 11, 64-bit.

1. Open the Start menu, write *PowerShell* and open it.
2. Paste this line and press Enter:

   ```powershell
   irm https://quilzo.io/install.ps1 | iex
   ```

3. Quilzo opens. From now on it is in the Start menu.

It asks for no administrator and no password, and there is no account to make.

To keep it in the taskbar, press its picture there with the right button while it is
open, and choose **Pin to taskbar**.

[Installing it from the zip](../INSTALL) is the other way. That page also says what Windows may
say about it, and where everything is kept.

## The window and the chat

The first screen says how many files are in your Downloads, with a button, **Show me**, and
offers to **Make a web app**. Under that is a box to write in. Press a button, or write what
you want in your own words, for example:

- *sort my downloads*
- *where is my ticket?*
- *make a website for my bakery*
- *put them back*
- *what did you do?*
- *help*

These are understood without any AI model and without the internet. When Quilzo does
not understand you, it says so and does nothing.

At the side:

- Under **Your web app** is the name of what you are making. Press it to open it. When there is
  none yet, press **Make one**.
- **New talk** begins again with an empty page. Your earlier talks are at the bottom, under
  **Earlier**.
- **Your agents** are the jobs Quilzo can do by itself, such as Downloads. Press one to
  see what it may do and what it never does.
- **What I did** lists the files it has put away, with a way to put them back.

An *agent* is a job that Quilzo does for you by rules you can see and change.

## Sort my downloads

Write *sort my downloads*, or press **Show me** on the first screen.

1. **It looks, and moves nothing.** You see how many files it would put away, and into
   which folders: bills and receipts, tickets and travel, pictures, and so on. The
   folders are made inside your Downloads folder.
2. **You choose.** Turn a folder off to leave its files where they are, or press
   **Leave it here** beside one file. **Go through them with me** shows the ones it is
   not sure about, one by one. When there is only one, it says **Look at it with me**.
3. **You say yes.** Press the button that says how many files it will put away. Or press
   **Not now**, and nothing happens.
4. **You can take it back.** Press the button that says how many it puts back, such as
   **Put these 23 back**, today or later.

What it never does: delete a file, write over a file, touch anything outside your
Downloads folder, open a program, or send anything anywhere. When you have the same file
twice, the second goes to a folder of its own and you decide.

A file that came in during the last day stays where it is, because you may still be using
it.

**Each evening.** Open **Downloads** under **Your agents** and turn on **Each evening at
7**. If the computer is off then, it is done when it is on again. While **Ask me first** is
on, it only looks and tells you; turn that off and it puts the files away by itself.

**Find a file.** Write *where is my insurance letter?* It looks at the names first.
**Look inside the papers too** reads the text in them as well. That happens on your
computer.

**Windows can delete downloads by itself.** A setting called Storage Sense does that
when it has been told to. Quilzo looks for it, and tells you when it is on.

## Make a web app

Press **Make a web app**. A second window opens, called **Your web app**. The first time, it
asks **What would you like to make?**

- **Choose a ready one:** a business, a product or app, a café or restaurant, a portfolio,
  a club or charity, or an event. Give it a name and press **Make it**. After a moment you
  can look at it and change it.
- **Or say it in your own words** and press **Start**. For example: *My cakes for birthdays
  and weddings, with pictures and prices.* With [an assistant](#connect-a-model) this
  becomes a talk: it shows you what it would make, and asks you. Without one you are offered
  the ready beginning that is nearest to what you wrote.

You are asked once: **Should people be able to write to you here?** With **Yes** there is a form
on it, and what people send comes to this computer. With **No** it shows how to reach you
instead. You can add a form later. In the box for your own words, the same question is a tick:
**People should be able to write to me there.**

Everything for your web app is in the list at the side of that second window: **Make** has
your pages, the look and the pictures; **Online** has **Publish**, **Put it
online** and **Backup**; **Customers** has **Messages**, **Bookings**, **Visitors** and
**Payments**; **Settings** has the rest.

Some of its lines can only come from you, such as your prices or the area you work in.
Quilzo does not make them up. It asks you for them before you publish, and leaves out the
ones you leave empty.

Nobody else can see any of this. It is on your computer, and only there. The next time, press
**Open my web app**.

Quilzo keeps one web app at a time. **Make something else instead** puts a new one in its
place. What you published stays under [Earlier versions](#earlier-versions). Changes that you
have not published are lost, so press **Publish** first if you may want them again.

## Change it

Open **Change it by hand**.

- **Press on any words** and write other words. When the old ones stand somewhere else too, you
  are asked whether to change them there. Your opening hours are the same in their table and in
  every sentence, whichever of them you change.
- **Press on a dashed box** and write what it asks for, such as your address. You are asked
  once: it goes everywhere it belongs, and the next one comes by itself.
- **Press on a picture** to choose another, or drop a photo from your computer on it. Dropped
  between two parts, the photo becomes a part of the page. You are asked what is in it
  afterwards.
- **Move the mouse over a part** and drag it by its handle to where you want it, or pull its
  row in the list at the side. **Move up** and **Move down** do the same. Escape puts it back.
- **Add one more** puts another line in a list or a table. **Add a part** adds something new.
- **Press on a link** and then on **Go to this page** to change the page it opens.
- **Press on something that comes from a list**, and a button leads you to where it is kept. What
  you change there is the same everywhere.
- **Undo** says what it takes back. **Do it again** brings it back.
- **Phone** and **Computer** show how it looks on each.
- **More** has the rest: the colours, the links at the top, what searches show, what else is
  kept with a page that came from elsewhere, and **Show as a list**, which has the same page as
  boxes to fill in.

**Look** has the colours, the letters and the shapes of the whole web app at once.
**Links at the top** has the row of links that people press to go from page to page.

**Ask for changes** is for saying it instead: *make the opening shorter*, *add a page with
our prices*. It needs [an assistant](#connect-a-model). Read what it wrote before you publish. A
model can be wrong about a price, a time or a name.

When it is as you want it, open **Publish**. You see what is new, and Quilzo tells you what
it thinks is wrong, such as a link that leads nowhere or a picture without a description.
**Publish** here means that this is now the finished version *on your computer*. Other
people see it only after you [put it online](#put-it-online).

## Pictures

Open **Pictures and files** to add your own.

- Write one sentence about each picture. It is read out to people who cannot see it.
- Quilzo makes smaller copies for phones by itself.
- A photo from a phone often holds the place where it was taken. Quilzo takes that out.

Use only pictures that you may use: your own, or ones whose owner allows it.

## Earlier versions

Every version that you published is kept.

1. Open **Publish**, then **Go back**.
2. Find the version by its name and its date, and press **Go back to this one**.

Its pages come back, and its name, its links at the top and its look with them. Nothing that you published
is lost by that: the version you left stays in the list too. Changes that you have not published
are not in the list, so press **Publish** first if you may want them again.

Is your web app online, and does it go there by itself when you publish? Then this changes
what other people see as well, and the page tells you so before you press. To change only
what they see, read [Put an earlier one back](#put-an-earlier-one-back).

## Connect Cloudflare

To show your web app to other people, it has to be on a computer that is always on.
Quilzo uses Cloudflare for that, a company that shows web pages to the world. Their free
plan is enough.

You do this once:

1. Open **Put it online**.
2. Press **Connect Cloudflare**. Their own page opens in your browser.
3. Sign in there, or make a free account.
4. Press **Authorize**, and come back to the window.

**If it asks for a key instead,** follow the three steps it shows: **Open Cloudflare**, press
**Continue to summary** and then **Create Token**, and put what you copied into the box. A key is
like a password, so show it to nobody.

The account is yours, and not ours. Quilzo keeps the connection on this computer in a
locked form, and uses it for your web app and for nothing else.

Turn on sign-in in two steps there, in your Cloudflare profile. Whoever takes over that
account can change your pages, and then also what happens to what people write in them.

**If it says that a key opens several accounts,** make one that opens only the account your
web app is in. That happens only when you made the key yourself and put it in by hand.

To end it, open **Put it online**, then **Disconnect Cloudflare**. What is online stays online
until you take it down, so do that first if you want it gone.

## Put it online

1. Publish what you made, so that your computer has a finished version.
2. Open **Put it online**. Before anything is sent, you see:
   - **which pages** everybody in the world will be able to read;
   - **what does not work online yet,** and stays here. The page says how to reach you
     instead, when you have told Quilzo your telephone number or email address;
   - **personal details that were found,** such as a telephone number or an email address.
     You may want them there. You are asked to look.
3. If people can write or book in it, you are asked once for a telephone number or an email
   address. The page says it where a message cannot be taken just then.
4. Press the button. When it is done you see the address, and you can send it to people.

**What goes there.** Finished pages, and a small *letterbox*. That is a little program in your
own account. It keeps what people send, locked, until this computer fetches it. Quilzo itself
stays here.

**When it stops.** It does not send pages with a secret key or a card number in them, nor a
picture whose hidden details it could not take out. It says where it is. Mend that, publish,
and try again.

**When you change something.** Publish it, and Quilzo sends it by itself. Only the files that
changed go. If something was found that you have not seen before, it waits for you under **Put it
online**, and so does what you change under **Settings**: press **Send the changes** there. Would
you rather send each change yourself? Press **Let me send it myself**.

**What works there while your computer is off:** the pages, the lists, the search, forms,
bookings with the free times, seeing and cancelling a booking, the calendar for your phone,
counting visits, the codes you print, the Buy buttons and the question box that quotes your
pages.

**What does not work online yet:** files sent with a form, comments, reviews, newsletters,
letters to people who wrote or booked, deposits, accounts for visitors, a chatbot that answers
in words of its own, pages that differ from visitor to visitor, and scripts of other companies.

**Pages that go by the date,** such as a list of what is coming, are made again once a day, when
Quilzo looks for messages, and go online by themselves. Nothing that you have not published goes
with them. While this computer is off, people see what was made last.

What is online is a finished copy. Nothing on your computer can be reached through it.

## Put an earlier one back

If the new version online is not right, open **Put it online** and press **Go back to an earlier
one**. Choose it by its date and put it back. Nothing has to be sent again.

Only the pages change. Messages and bookings stay. If the earlier one has no page for bookings
yet, the links people have to see or cancel theirs do not open there, and the list says so
before you press.

What is on your computer does not change by that. Mend it there, publish it, and press **Send
the changes**. After going back, what you publish waits here until you send it. To have it go by
itself again, press **Send it by itself**.

## Take it down

Open **Put it online**, then **Take it off the internet**, and press **Take it down**. First
Quilzo fetches what is waiting. Then everything there is deleted, and the address shows
nothing. What you made, and what people sent, stays on your computer, and you can put it
online again.

If what waits cannot be fetched, nothing is deleted. You are asked whether to try again, to
delete it unread, or to keep it all online.

Cloudflare itself can bring back what was deleted from its databases for up to 30 days. What
people wrote is still locked then.

Other people may have kept a copy of what was public, and search engines show an old copy for
a while. Nobody can take those back for you, so look before you put something online.

## Messages

Open **Messages**. Everything people wrote is there, in one list, and what is **New since you
last looked** comes first. **Write back** opens your own mail program. Quilzo sends nothing
itself.

**When they come.** Quilzo looks when you open it, every 5 minutes while it is open, and every
minute while **Messages** or **Bookings** is in front of you. While it is closed it looks every
15 minutes, as long as this computer is on. To look at once, press **Look now**. The line above
the list says when it last looked.

**Probably junk** is folded at the end, with the reason for each. Look there now and then: a real
message can be among them. Junk is never counted as new.

**Also sent** has what came by a form that is not there any more.

**How long they are kept.** Each form says it, under **Your forms**. After that a message is
deleted by itself. When you delete one yourself, its locked copy online goes with the next look.

**To get them into a spreadsheet,** press **Download them** beside the form.

## Bookings

Open **Bookings**. The first time, say when you are open and what people can book, and then
choose the page they book on. People need to book a day ahead unless you change that: with less,
somebody could be booked for the morning before you knew of it.

Online, the letterbox decides who gets a time. Two people can press for the same one at the same
moment, and only one of them gets it.

Nobody gets a letter. After booking, the page gives people a link to see or cancel it, and an
entry for their own calendar.

- **Somebody rang?** Press **Add a booking yourself**. **Block a time** is for the dentist.
  *Online too* means that nobody else can book that time now. *Kept here* means that there is no
  internet just then, and that people can still book it until there is.
- **Two people have 10:00.** That happens when one booked online while you wrote down the other
  here. Call one of them.
- **This was on Tuesday. Did you see them?** They booked, and this computer was off until the
  time had passed. Call them.
- **Outside your new hours.** You changed your hours, and those bookings were made before. They
  stand.
- **Clear these 40 bookings.** So many came so fast that a program probably made them. Take the
  tick away from any that is real.

**In the calendar on your phone.** Open **See them in the calendar on your phone** and make the
address. Put it in your calendar app as a calendar to follow. It shows when each booking is and
for what, and never who. New bookings can take half a day to show in your calendar. Who booked is
in Quilzo.

## Orders

**Orders** stands in the menu once something you sell has a price. Nobody can order in your web app
yet. This is how an order is looked after once one is here.

- **New.** Somebody wants something and waits for your answer. **Take it** says yes, and **Say no**
  asks why not. After 7 days without an answer an order is over by itself.
- **To do.** You said yes. Press **It is ready** or **I have sent it**, and then **Handed over and
  paid**. Where they pay by bank, look in your bank app first and then press **The money came**.
- **Finished.** A wrong press is put right with **That was a mistake**, up to 30 days later. Said too
  early that it is paid? Press **The money did not come**.

Nothing is sent to anybody. After each press, tell them yourself.

**How many you have.** Count what is on the shelf and write it down. From then on Quilzo takes away
what you hand over, and says when you would promise more than there is. Leave it empty for what you
can always make.

**Find a number.** Every order has a number of eight figures, such as 4827 1357. Write it in the box
on top. One wrong figure is noticed.

**The paper in the parcel.** Under **More**, **Print the paper** makes a sheet of A4 with what was
ordered. It is a copy of the order. What you need for your taxes is something else.

**About this shop.** The name, the address, the telephone number, how people can pay, and what
happens with a wrong or broken thing. It stands at the foot of every page. When you sell from home,
choose **No shop to visit**, and nobody is told where you live.

For a shop in Nepal the card also says what the country asks for: the listing with the Department of
Commerce, which costs nothing, what to have ready for it, and a page where people can complain.
Quilzo does not make the electronic invoice that you give with an order, also for cash.

Who ordered is forgotten 30 days after an order that came to nothing, and some years after one that
was handed over: 5 in Nepal, 3 in the United States. **Forget who it was**, under **More**, does it
earlier.

Your orders are locked on your computer. They open only for you, signed in to Windows. So make a
copy of your web app with a password now and then. Opened on another computer, it has your orders.
Without one, orders that do not open any more are lost. **Begin an empty list** then puts them
aside, and deletes none.

## Visitors

**Visitors** shows how many pages were opened, how many visits there were, which pages, which
sites people came from, and which of your printed codes.

It counts visits and never people: somebody who comes twice is two visits. Nobody gets a cookie.
A browser that asks not to be counted is not counted, so the real number is a little higher.

**Codes to print** makes a code for a poster, a card or a box. Put your web app online first: a
code holds its address. Try each with your own phone before you print it.

**Counting stopped for today.** The free account allows only so much in a day, and the letterbox
keeps the last of it for messages and bookings. The day begins again at midnight in Greenwich.

## Payments

You can sell what has a price in your lists. Stripe, a payment company, takes the cards and pays
you. Make an account there and put its key in under **Payments**. Quilzo never sees a card and
keeps no order. The orders are at Stripe, and **Show the latest orders** reads them from there.

Deposits for bookings do not work online yet.

## What is locked, and what waits

**Locked:** what people write in a form, and the name, address, telephone number and note of
whoever books. It is locked in their own browser before it is sent. The key is on this computer,
and in the encrypted copies you make of it. Cloudflare keeps what it cannot read.

There are two locks on it. One is of the kind that has been trusted for many years. The other
was made to hold against a quantum computer, a new kind of computer that may one day open many
of today's locks. Somebody who keeps a locked message until then would have to break both.

**Not locked:** when somebody booked and for what, which form was used and when, and the counts
of visits. The letterbox needs the times to know what is free. Cloudflare also sees the internet
address of whoever opens a page, as any company does that shows pages to the world.

**How long it waits there.** What this computer has fetched stays online, locked, for 14 more
days, so that a copy of your web app can still get it. What nobody fetches is deleted after 180
days, and a booking never before its day.

**When the computer is off for long.** After 60 days in which nobody fetched anything, the
letterbox takes nothing more, and your pages say how to reach you. It takes messages again as soon
as Quilzo has looked.

**What the free account can do in one day** is about 2,000 messages, 300 bookings and 6,000 counted
visits. After that the page says how to reach you, until midnight in Greenwich. The pages
themselves go on opening.

**Renew the lock** once a year, under **Put it online**. Older messages still open.

## Connect a model

Quilzo can have an assistant: an AI *model*, which reads and writes text. You do not need one
to sort files, to use a ready web app or to change it by hand. You need one to say in your own
words what to make or change.

The choice is yours, and so is the connection. Open **Your assistant**, under
**Settings**.

- **One that runs on your computer,** with a program such as Ollama or LM Studio. It costs
  nothing for each question, and what you write does not leave the computer. It needs a
  fairly strong computer. Start that program and fetch a model in it. Then open **Your
  assistant** again: it is the first in the list. Press **Connect**.
- **One from a company on the internet.** You need an account with them and a *key*, a long
  password that they give you there. They may ask money for each question. Choose who, paste
  the key, choose a model and press **Connect**. The key is kept in a locked form and is not
  shown again.

Before a question goes to a company, Quilzo takes email addresses, telephone numbers and bank
account numbers out of it, and puts them back in the answer. Card numbers and keys are never
sent. The rest is read by that company, under its rules: what you ask, the text of the pages
it has to change, also ones you have not published, and what it looks up for you.

What a model may do is decided by Quilzo, and not by the model. It cannot publish and it
cannot put anything online. You do.

## Commands and Claude

You do not need this. It is for people who type commands, or who use Claude on this computer.

Open **Settings** and press **Let commands and Claude work here**. They can then look at
your pages and change your web app. They cannot read what people wrote to you, and they do not
write in your calendar. Nobody else sees a change before you publish it. Press **Let them work here
no more** to end it.

What goes online, comes down or is cancelled they can only ask for. You then see it in the window,
for example **Claude asks to put this online**, with **Look at it**, **Yes** and **No**. The first
time it is **Look at it** and **No**, because you choose the name first. Nothing happens before you
press, and after a day the question goes away by itself.

| Write | What it does |
|---|---|
| `quilzo online status` | says where it is, when it was last looked and how many came |
| `quilzo online look` | says what would go, and sends nothing |
| `quilzo online fetch` | fetches what people sent |
| `quilzo online test` | tries the letterbox as a visitor would |
| `quilzo online put`, `back`, `down` | asks you to put it online, go back, take it down |
| `quilzo online auto on`, `auto off` | asks you whether what you publish goes online by itself |
| `quilzo online pause`, `resume` | asks you to take no bookings, or to take them again |
| `quilzo online backup` | asks you to make a copy of everything |

## Back up, and move to a new computer

Your work is only on your computer, so keep a copy somewhere else.

**Make a copy**

1. Open **Backup** and press **Make a copy**.
2. You see a **key**. Write it down, and keep it somewhere else than the file.
   Without it nobody can open the copy, and we cannot help you either.
3. Press the button that saves the file. It ends in `.qzb` and is in your Downloads. Keep it
   on a memory stick or another computer.

**Open it on the new computer**

1. Install Quilzo there and press **Make a web app**.
2. You do not have to make one. Open **Backup** and find **Open a copy again**.
3. Choose the file, write the key and press **Open this copy**. The window opens again by
   itself, and shows the copy.

It takes the place of what is there. What was there before is kept beside it.

The copy has your web app and what belongs to it: also the messages, the bookings and the key
that opens new ones. It does not have your Downloads or your talks with Quilzo. Connect
Cloudflare and your model again on the new computer.

Quilzo then fetches again what came online since the copy was made, as far back as 14 days. If
the copy is older, it says so, for example: *Messages between 3 and 10 December are in neither.*
So make a copy every week or two.

**If you changed your hours after the copy was made,** it asks which to use: those that are
online, or the ones from the copy.

**The old computer stops by itself.** Only one computer fetches what people send. The other one
says **Another computer looks after this now.**

## When a computer breaks or is stolen

**It broke.** Open your last copy on another computer, as above, and connect Cloudflare. Your web
app was online the whole time, and what people sent waits there.

**It broke and you have no copy.** Then nobody can open what people sent before, because the key
was on that computer. You can still delete the pages in your Cloudflare account.

**It was stolen, or a copy of it was.** From a computer you still have:

1. Open **Put it online**, then **The lock on what people send**, and press **It was stolen,
   change the locks**. What people send from then on has a new lock, and your pages are sent
   again.
2. End the old computer's way into your Cloudflare account, or whoever has it could still change
   your pages. **If you put a key in the box** when you connected: make a new key at Cloudflare,
   delete the old one there, press **Disconnect Cloudflare** in Quilzo and connect with the new
   one. **If you signed in and pressed Authorize:** open your profile at Cloudflare, find Quilzo among
   the apps you allowed and take it away. Then connect again.
3. The calendar on your phone stops, because its address was changed too. Make a new one under
   **Bookings**, **See them in the calendar on your phone**.

What was fetched before is on the stolen computer. Your Windows password is what stands before
it.

**Your pages online are not the ones you sent.** Then somebody changed them there. End the way in
that they may have, as in step 2, connect again, and press **Put mine back**.

## Remove Quilzo

1. If something is online that you do not want there, [take it down](#take-it-down) first. Nothing
   fetches what people send once Quilzo is gone.
2. In Windows, open **Settings**, **Apps**, **Installed apps**.
3. Press the three dots beside Quilzo and choose **Uninstall**.

What you made stays: your web app in the folder `%USERPROFILE%\Quilzo`, and your talks and
settings in `%LOCALAPPDATA%\Quilzo`. Write either in the address line of a folder window to open
it. Delete them yourself if you want them gone too. The files it sorted stay in your Downloads.

**Giving the computer to somebody else?** Open **Put it online** and press **Disconnect
Cloudflare** before you remove Quilzo. Otherwise the key to your account stays in the second
folder, locked for your Windows account.

## When something goes wrong

**Windows says it protected your PC.** Windows does not know who made Quilzo yet.
[Installing it](../INSTALL) says what that means and what to press.

**It asks for WebView2.** That is the part of Windows that shows pages. It comes with
Microsoft Edge, and nearly every computer has it. Get *WebView2 Runtime* from microsoft.com,
install it, and open Quilzo again.

**It does not understand me.** Write *help* to see what it can do. It is not very much yet, and
[the list of what it does not do](../README.md#what-it-does-not-do-yet) is honest about that.

**I cannot find a file after sorting.** Write *where is*, and a word from its name. Or write
*put them back*.

**The model does not answer.** Open **Your assistant** and press **Try it**. It tells you what the
company answered: often a wrong key, or no money left there. Everything else keeps working.

**Nothing comes under Messages.** Look at the line above the list: it says when Quilzo last looked,
and what is the matter when it could not. What people send meanwhile waits online, locked.

**It says: Messages: getting ready.** The letterbox was put there just now and does not answer yet.
Your pages are online already, and say how to reach you until it does. Quilzo tries again by
itself.

**It does not go online.** Read what it says. When it found a secret or a card number, it says
on which page. When Cloudflare refused, connect it again and try once more: nothing is lost
and nothing is there twice.

**Something else.** Tell us at
[github.com/Quilzo/Quilzo/issues](https://github.com/Quilzo/Quilzo/issues). Write what you did,
what you expected and what happened. Everybody can read it, so leave out anything private.

**You found a way to break in.** Please do not write that in public.
[How to tell us](../SECURITY.md) is on a page of its own.

---

People who work on the program itself will want
[the engine's reference](cms.md), with every command and setting, and
[how to take part](../CONTRIBUTING.md).
