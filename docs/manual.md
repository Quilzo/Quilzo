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
- [Connect a model](#connect-a-model)
- [Back up, and move to a new computer](#back-up-and-move-to-a-new-computer)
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
- **New talk** begins again with an empty page. Your earlier talks are listed under it.
- **Your agents** are the jobs Quilzo can do by itself, such as Downloads. Press one to
  see what it may do and what it never does.
- **What I did** lists everything it has done, with a way to take it back.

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

Press **Make a web app** in the window. The part of Quilzo that makes it opens there. The
first time, it asks **What would you like to make?**

- **Say it in your own words.** For example: *My cakes for birthdays and weddings, with
  pictures and prices.* This needs [a model](#connect-a-model). Without one you are
  offered the ready beginning that is nearest to what you wrote.
- **Or choose a ready one:** a business, a product or app, a café or restaurant, a
  portfolio, a club or charity, or an event. This needs nothing else.

Then give it a name and press **Make it**. After a moment you can look at it and change it.

Some of its lines can only come from you, such as your prices or the area you work in.
Quilzo does not make them up. It asks you for them before you publish, and leaves out the
ones you leave empty.

Nobody else can see any of this. It is on your computer, and only there. The next time, press
**Open my web app**.

Quilzo keeps one web app at a time. **Make something else instead** puts a new one in its place,
and what you published before stays under [Earlier versions](#earlier-versions).

## Change it

Open **Change it by hand**.

- **Press on any words** and write other words.
- **Press on a picture** to choose another.
- **Press on a part of the page** to move it up or down, copy it or take it away. The plus
  sign adds a part.
- **Undo** takes back the last change, and the one before it. **Put back** brings it again.
- **Telephone** and **Computer** show how it looks on each.
- **Show as a list** shows the same page as boxes to fill in, if that is easier for you.

**Look** has the colours, the letters and the shapes of the whole web app at once.
**Menus** has the row of links that people press to go from page to page.

**Ask for changes** is for saying it instead: *make the opening shorter*, *add a page with
our prices*. It needs [a model](#connect-a-model). Read what it wrote before you publish. A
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
2. Find the version by its date and press **Go back to this one**.

Nothing is lost by that. The version you left stays in the list too.

This is for the copy on your computer. For the one that other people see, read
[Put an earlier one back](#put-an-earlier-one-back).

## Connect Cloudflare

To show your web app to other people, it has to be on a computer that is always on.
Quilzo uses Cloudflare for that, a company that shows web pages to the world. Their free
plan is enough.

You do this once:

1. Open **Put it online**.
2. Press the button to connect Cloudflare. Their own page opens in your browser.
3. Sign in there, or make a free account.
4. Allow Quilzo to put pages there, and come back to the window.

The account is yours, and not ours. Quilzo keeps the connection on this computer in a
locked form, and uses it to put your pages online and for nothing else.

To end it, open **Put it online** and disconnect it. What is online stays online until you
take it down, so do that first if you want it gone.

## Put it online

1. Publish what you made, so that your computer has a finished version.
2. Open **Put it online**. Before anything is sent, you see:
   - **which pages** everybody in the world will be able to read;
   - **what is left out.** Forms, bookings, comments and signing in need a program that
     answers them, and there is none online yet. The page says how to reach you instead,
     when you have told Quilzo your telephone number or email address;
   - **personal details that were found,** such as a telephone number or an email address.
     You may want them there. You are asked to look.
3. Press the button. When it is done you see the address, and you can send it to people.

**When it stops.** It does not send pages with a secret key or a card number in them, nor a
picture whose hidden details it could not take out. It says where it is. Mend that, publish,
and try again.

**When you change something.** Publish it, and Quilzo sends it by itself. Only the files that
changed go. If something was found that you have not seen before, it waits for you under **Put it
online**. Would you rather send each change yourself? Press **Let me send it myself** there.

Your computer can be off afterwards. What is online is a copy that is finished: it does not
change by itself, and nothing on your computer can be reached through it.

## Put an earlier one back

If the new version online is not right, open **Put it online** and press **Go back to an earlier
one**. Choose it by its date and put it back. Nothing has to be sent again.

What is on your computer does not change by that. Mend it there before you put the next
version online.

## Take it down

Open **Put it online** and choose to take it down. The address then shows nothing. What you
made stays on your computer, and you can put it online again.

Other people may have kept a copy of what was public, and search engines show an old copy for
a while. Nobody can take those back for you, so look before you put something online.

## Connect a model

A *model* is the kind of AI that reads and writes text. You do not need one to sort files, to
use a ready web app or to change it by hand. You need one to say in your own words what to
make or change.

The choice is yours, and so is the connection. Open **Your assistant**, under
**Settings**.

- **One that runs on your computer,** with a program such as Ollama or LM Studio. It costs
  nothing for each question, and what you write does not leave the computer. It needs a
  fairly strong computer. Start that program first, and Quilzo finds it.
- **One from a company on the internet.** You need an account with them and a *key*, a long
  password that they give you there. They may ask money for each question. Choose who, paste
  the key, choose a model and press **Connect**. The key is kept in a locked form and is not
  shown again.

Before a question goes to a company, Quilzo takes email addresses, telephone numbers and bank
account numbers out of it, and puts them back in the answer. Card numbers and keys are never
sent. The rest of what you ask is read by that company, under its rules.

What a model may do is decided by Quilzo, and not by the model. It cannot publish and it
cannot put anything online. You do.

## Back up, and move to a new computer

Your work is only on your computer, so keep a copy somewhere else.

**Make a copy**

1. Open **Backup** and press **Make a copy**.
2. You see a **key**. Write it down, and keep it somewhere else than the file.
   Without it nobody can open the copy, and we cannot help you either.
3. Keep the file on a memory stick or another computer.

**Open it on the new computer**

1. Install Quilzo there and press **Make a web app**.
2. You do not have to make one. Open **Backup** and find **Open a copy again**.
3. Choose the file, write the key and press **Open this copy**.

It takes the place of what is there. What was there before is kept beside it.

The copy has your web app and what belongs to it. It does not have your Downloads or your
talks with Quilzo. Connect Cloudflare and your model again on the new computer.

## Remove Quilzo

1. If something is online that you do not want there, [take it down](#take-it-down) first.
2. In Windows, open **Settings**, **Apps**, **Installed apps**.
3. Press the three dots beside Quilzo and choose **Uninstall**.

What you made stays: your web app in the folder `%USERPROFILE%\Quilzo`, and your talks and
settings in `%LOCALAPPDATA%\Quilzo`. Write either in the address line of a folder window to open
it. Delete them yourself if you want them gone too. The files it sorted stay in your Downloads.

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
