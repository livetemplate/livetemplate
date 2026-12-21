# How an update works

When the data of an app changes, LiveTemplate sends only the changes to the browser. The browser then changes only those parts of the page. This document explains one such update.

This document describes the code after the last step of the [roadmap](../plans/update-flow/roadmap.md). The current code does the same work, but it mixes some stages or does them in a different sequence. Each step of the roadmap makes this document true for more stages.

## An example

This template shows a list of tasks:

```html
<h1>{{.Title}}</h1>
<p>{{len .Todos}} to do</p>
<ul>
  {{range .Todos}}
  <li data-key="{{.ID}}">{{.Text}}</li>
  {{end}}
</ul>
```

The browser first loads the page as usual HTML. Then it opens a connection to the server. The first message contains all parts of the page. The two messages in this example have the current format, which step M3b changes:

```json
{
  "s": ["<h1>", "</h1><p>", " to do</p><ul>", "</ul>"],
  "0": "Today",
  "1": "2",
  "2": {
    "s": ["<li data-key=\"", "\">", "</li>"],
    "d": [{"0": "1", "1": "Write docs"}, {"0": "2", "1": "Review PR"}],
    "m": {"idKey": "0"}
  }
}
```

`s` is the fixed HTML. LiveTemplate divides it at each location for a value. We call such a location a slot, and each slot has a number. Slot `0` is the title, slot `1` is the number of tasks, and slot `2` is the list.

In the list, `d` contains the rows. Each row has slots also, and their numbers start at `0`. Each row has a key, which is its name. `m` tells the browser which slot contains the key. In this example, it is slot `0`, the ID of the task.

We call this structure a tree, because a slot can contain more slots.

The user then adds a task. The server sends only this:

```json
{"1": "3", "2": [["a", [{"0": "3", "1": "Ship it"}]]]}
```

Slot `1` changes to 3, and the list gets one more row. `a` tells the browser to add the row at the end. The browser has the fixed HTML, and thus the server does not send it again.

## The stages

There are eleven stages. The server does Compile one time, when the app starts. Each update uses the other ten stages:

```mermaid
%%{init: {"theme": "base", "themeVariables": {"primaryColor": "#FFFFFF", "primaryBorderColor": "#CED6DF", "primaryTextColor": "#0F1A2B", "lineColor": "#5A6472", "fontSize": "15px"}}}%%
flowchart TD
    data["2 Data"] e1@--> build["3 Build"]
    compile["1 Compile"] e2@--> build
    build e3@--> diff["4 Diff"]
    copy["Copy of what the browser has"] e4@--> diff
    diff e5@--> encode["5 Encode"]
    encode e6@--> retain["6 Retain"]
    retain e7@--> copy
    encode e8@--> send["7 Send"]
    send e9@--> decode["8 Decode"]
    decode e10@--> merge["9 Merge"]
    merge e11@--> render["10 Render"]
    render e12@--> page["11 Change the page"]
    e1@{ animate: true }
    e2@{ animate: true }
    e3@{ animate: true }
    e4@{ animate: true }
    e5@{ animate: true }
    e6@{ animate: true }
    e7@{ animate: true }
    e8@{ animate: true }
    e9@{ animate: true }
    e10@{ animate: true }
    e11@{ animate: true }
    e12@{ animate: true }
    classDef server fill:#FBF1DC,stroke:#A8741A,stroke-width:2px,color:#0F1A2B
    classDef browser fill:#E3EAF2,stroke:#2F5D8A,stroke-width:2px,color:#0F1A2B
    classDef kept fill:#E4F0E6,stroke:#3B7A4A,stroke-width:2px,color:#0F1A2B
    class compile,data,build,diff,encode,retain,send server
    class decode,merge,render,page browser
    class copy kept
```

The yellow stages are on the server, and the blue stages are in the browser. The green box is the copy that the server keeps. This table shows each stage in the example:

| Stage | What it does | In the example |
|---|---|---|
| 1 Compile | Reads the template one time, and finds the fixed HTML and the slots. | Three slots |
| 2 Data | Reads the data of the app. | Three tasks |
| 3 Build | Puts the data into the slots. | The full page, as a tree |
| 4 Diff | Compares the new tree with the copy of what the browser has. | Slots 1 and 2 changed |
| 5 Encode | Writes the changes as a message. | The short message in the example |
| 6 Retain | Keeps the new tree as the copy for the next update. | The copy has three tasks |
| 7 Send | Sends the message to the browser. | |
| 8 Decode | Reads the message. | |
| 9 Merge | Puts the changes into the tree of the browser. | The tree has three tasks |
| 10 Render | Writes the tree as HTML. It writes a short marker in place of each row that did not change. | The title, the number 3, and the new row |
| 11 Change the page | Compares this HTML with the page, and changes only the differences. It does not change a row with a marker. | The number changes, and one new row appears |

## The parts of a stage

Each stage has the same kinds of part, on the server and in the browser. These are the parts of the stage Diff in the example:

| Kind | What it is | In Diff |
|---|---|---|
| Value | The data that goes into the stage or comes out of it. | Two trees go in, and the changes come out |
| Transformer | It changes a value from one form to a different form. It decides nothing. | None. Encode has one: it writes the changes as JSON |
| Hydrator | It puts data into a fixed form. | None. Build has one: it puts the data into the slots |
| Rule | "If X is true, do Y." The rules are one short list, and the first rule that applies wins. | "If the two values are equal, do not send the value" |
| Decision | The record that a rule makes. | "Slot 0: not sent, because it is equal" |
| Promise | What the stage guarantees to the next stage. A test examines it. | The old tree with the changes is equal to the new tree |
| State | What the code keeps between two updates. | The copy of what the browser has |

A rule tells a stage what to do. A promise tells what is true after the stage.

## Three promises of a correct update

An update is correct when these three promises are true:

1. After each update, the copy on the server and the tree of the browser are the same.
2. After each update, the page is equal to the full page that Go makes from the same data. Only the items in promise 3 can be different.
3. The page keeps what the user typed, selected or opened, until the server sends a new value for that item. To know this, the client compares the new value from the server with the last value from the server.

One question is open: does a new value from the server also replace the text in a field while the user types in that field? The owner of the projects decides this in step M4.

Most old bugs broke one of these promises. Today, no code examines promise 1 while an app runs. If the browser cannot apply an update, the server does not know this.

## The way back

A click goes from the browser to the server. It has its own stages: find the action, decide if it can go, collect the data, mark the page, and send the click. The server runs the action and sends a reply. Then the stages of an update start.

The connection between the browser and the server is one value with six named states. These stages have the same kinds of part.

## The problems today

The roadmap fixes these problems in steps. Each step has a name, for example M0. No step is complete.

| Problem | Example | Step |
|---|---|---|
| An update does not make sure that a value is safe in its location. | A link from a user can start code. | M0 |
| Almost no test compares the page with the correct page. | A list lost rows, and no test failed. | M1 |
| We do not see the reason for an update. | In handcar, a small change sent approximately 420 KB. We did not find this for five months. | M2 |
| Some templates work for the first page, but not for a small update. | The server sends the full page for each change. | M3a |
| A message can have a different form when a list becomes empty. | This caused four bugs. We fixed them, but the cause is still there. | M3b |
| Three parts of the client read the changes to a list. | They do not agree, and each part has different bugs. | M4 |
| The client has special code for each item that the user can change. | This code does not include all cases. Thus, handcar repairs its page after an update. | M4 |
| The app can lose a click. | The user clicks while the client connects again. | M5 |
| An unknown action reports success. | A developer types an incorrect name for an action, and sees no error. | M5 |

The [details](update-flow-details.md) give the rules and the code of each stage. They are for the person or the agent who changes the code.
