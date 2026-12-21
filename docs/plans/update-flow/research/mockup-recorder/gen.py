import json
rec=json.load(open('scratch/recorder/recording.json'))
C='https://github.com/livetemplate/livetemplate/blob/v0.39.6/'; B='https://github.com/livetemplate/client/blob/v0.39.6/'
def core(f,l,fn): return {"repo":"core","file":f,"line":l,"func":fn,"url":f"{C}{f}#L{l}"}
def cl(f,l,fn): return {"repo":"client","file":f,"line":l,"func":fn,"url":f"{B}{f}#L{l}"}
def G(id,title,mode,rules,since): return {"id":id,"title":title,"mode":mode,"since":since,"rules":[{"id":f"{id}{i+1}","when":w,"then":t} for i,(w,t) in enumerate(rules)]}
st=[]
def S(id,name,side,does,code,groups,promise=None,check=None,valueSince="M2",keeps=None):
    st.append({"id":id,"name":name,"side":side,"does":does,"code":code,"valueSince":valueSince,"ruleGroups":groups,"promise":promise,"check":check,"keeps":keeps})
S("click","Click","browser","Finds the action that the user wants.",cl("dom/event-delegation.ts",235,"setupEventDelegation"),[
 G("e","Which action does the element name?","first",[("The element has an lvt-on attribute for this event","use its value"),("It is a button with a name, outside a form","use the name of the button"),("It is a form with lvt-form:no-intercept","let the browser send the form"),("It is another form, and the user submits it","use the name of the button or the form"),("None of these","ask the parent element")],"M5"),
 G("g","Can the action go now?","first",[("The form has no connection yet","let the browser send the form"),("The element is outside the live part","send nothing"),("No element names an action","send nothing"),("The pointer moved inside the same element","send nothing"),("It is a drag event without an action","send nothing"),("The key is not the key in lvt-key","skip this element"),("The last event was too recent (throttle)","drop the event"),("The user continues to type (debounce)","wait"),("None of these","send the action")],"M5")],
 "One event sends one action or none.",None,"today")
S("up","Send the click","connection","Gives the action to the connection.",cl("livetemplate-client.ts",1281,"send"),[
 G("s","How does the message go to the server?","first",[("The client selects a connection at this moment","keep the message and send it later"),("There is no WebSocket","send an HTTP request"),("The WebSocket is open","send the message through the WebSocket"),("The WebSocket is not open yet","send an HTTP request")],"M5")],
 "The connection loses no action.",None,"today",keeps="connection")
S("action","Run the action","server","Calls the Go method of the app.",core("dispatch.go",112,"DispatchWithState"),[
 G("m","What is this message?","first",[("The browser sent too many messages","reply with an error"),("The message is not correct JSON","drop the message"),("It is a ping","reply with a pong"),("It is a part of a file upload","give it to the upload code"),("It is a link to the same page","run Mount again"),("None of these","run the action")],"M5"),
 G("r","Which data does the server use after the method?","first",[("The app does not permit the action","keep the old data and show an error"),("No method has this name","keep the old data"),("The method returns errors for fields","keep the old data and show the errors"),("The method returns another error","keep the old data and show an error"),("None of these","use the new data")],"M5")],
 "An action name starts one method or none.",None,"M5")
S("data","Data","server","Reads the data that the template needs.",core("internal/context/data.go",92,"BuildDataMap"),[
 G("d","What is the data of the app?","first",[("It is empty","give the template only the lvt helpers"),("It is a struct","copy the fields and call the methods that the template names"),("It is a map","copy the entries"),("None of these","give it to the template as it is")],"M3a")],
 "The template finds each name that it reads.",None,"M3a")
S("build","Build","server","Puts the data into the slots of the template.",core("internal/parse/api.go",62,"BuildTree"),[
 G("k","What is the key of a row?","first",[("The key attribute has more than one part","use the full text of the attribute"),("The key attribute is one value","use this value"),("The key is on an element inside the row","use the key of that element"),("The row has no key","calculate a key from its values")],"M3b")],
 "The data cannot change the number of slots.",{"compares":"The HTML of the new tree","with":"The page from html/template","since":"M3a"},"M3a")
S("diff","Diff","server","Compares the new tree with the server copy.",core("internal/diff/tree_compare.go",27,"CompareTreesAndGetChangesWithPath"),[
 G("c","What changed in this slot?","first",[("The new slot has no value","send nothing"),("The server copy has no value here","send the value"),("The two values are equal","send nothing"),("The slot contains the same list","use the list rules"),("The HTML around the values changed","send this part again"),("Only values in this part changed","compare each value in it"),("A text became a part of the page","send the part"),("None of these","send the new value")],"M2"),
 G("x","Must the server send the full list?","first",[("It cannot read one of the lists","yes: not-a-list"),("The HTML of a row changed","yes: row-statics-changed"),("A row has no key","yes: no-key"),("The copy cannot show the old form of a row","yes: no-row-shape"),("Two rows have the same key","yes: repeated-key"),("New rows are in more than three locations","yes: scattered-inserts"),("A row changed its form","yes: row-shape-changed"),("The change to a row is too large for one message","yes: update-not-expressible"),("None of these","no: send only the changes")],"M2"),
 G("l","Which changes does the list need?","all",[("A row is gone","send: remove the row"),("A row has different values","send: update the row"),("A row is new","send: add the row"),("The two lists have the same rows, in a different order","send: the new order")],"M2")],
 "The server copy with the changes is equal to the new tree.",{"compares":"The server copy, with the changes","with":"The new tree","since":"M3b"},"M2")
for r,l in zip(st[-1]["ruleGroups"][2]["rules"],[("generateRemovalOps",680),("generateKeptItemUpdateOps",300),("generateInsertionOps",718),("GenerateRangeDifferentialOperations",172)]): r["code"]=core("internal/diff/range_ops.go",l[1],l[0])
for i,(f,l,fn) in {2:("internal/diff/tree_compare.go",142,"compareDynamicSegments"),3:("internal/diff/tree_compare.go",339,"handleRangeMatch"),4:("internal/diff/tree_compare.go",381,"handleNestedTreeNodes"),7:("internal/diff/tree_compare.go",300,"handleChangedField"),1:("internal/diff/tree_compare.go",193,"handleNewField")}.items(): st[-1]["ruleGroups"][0]["rules"][i]["code"]=core(f,l,fn)
S("encode","Encode","server","Writes the changes as a message.",core("internal/build/types.go",542,"MarshalJSON"),[],"The message contains all the changes, and nothing else.",{"compares":"The message, after the server reads it again","with":"The changes from Diff","since":"M3b"},"today")
S("retain","Retain","server","Keeps the new tree as the server copy.",core("template.go",1858,"generateDiffBasedTree"),[
 G("p","Does the server copy change?","first",[("The first Build failed","keep a tree that it makes from the HTML"),("This is the first update","keep the full tree"),("Nothing changed","keep the old copy"),("None of these","keep the new tree")],"M2"),
 G("q","Can the copy of the list use less memory?","first",[("The list is empty, or is already small","no"),("A row is not a part of the page","no"),("A row contains a list","no"),("The rows have different HTML","no: keep the full rows"),("None of these","yes: keep only the keys and a hash of each row")],"M2")],
 "The server copy is equal to the tree in the browser.",None,"M3b",keeps="server")
S("down","Send","connection","Sends the message to the browser.",core("internal/session/registry.go",255,"Send"),[
 G("t","How does the message go to the browser?","first",[("The browser sent an HTTP request","reply to this request"),("The connection is closed","report an error"),("There is space in the queue","put the message in the queue"),("The queue is full","close the connection")],"M5")],
 "The browser gets all messages, in sequence.",None,"today",keeps="connection")
S("decode","Decode","browser","Reads the message.",cl("livetemplate-client.ts",627,"handleWebSocketPayload"),[
 G("o","What is this message?","first",[("It is not correct JSON","drop the message"),("It is a pong, the reply to a test of the connection","mark the connection as good"),("It is an error","tell the page about the error"),("It is a reply to a file upload","give it to the upload code"),("None of these","it is an update")],"M4")],
 "Each value has a label: text, part or list changes.",None,"M4")
S("merge","Merge","browser","Puts the changes into the browser copy.",cl("state/tree-renderer.ts",222,"applyUpdate"),[
 G("u","What happens to this slot?","first",[("The value is a set of list changes","change the rows of the list"),("The value is a text","replace the text"),("The slot contains no part of the page","keep the new part"),("The new part is different from the old part","replace the part"),("None of these","change only the values in it")],"M4"),
 G("v","What does each list change do?","all",[("Remove","delete the row with this key"),("Update","change the values of the row"),("Add","put the new rows into the list"),("New order","move the rows")],"M4")],
 "The browser copy is equal to the new tree on the server.",{"compares":"The browser copy","with":"The new tree on the server","since":"M4"},"M4",keeps="browser")
S("render","Render","browser","Writes the HTML from the browser copy.",cl("state/tree-renderer.ts",282,"reconstructFromTree"),[
 G("w","What does this slot become?","first",[("The slot has no value","write nothing"),("The page changes the rows of this list directly","write a placeholder"),("The value is empty","write nothing"),("The value is a list","write each row"),("The value is a part of the page","write this part"),("The value is a text","write the text")],"M4")],
 "The same copy always gives the same HTML.",{"compares":"The HTML from the client","with":"The page from html/template","since":"M4"},"M4")
S("patch","Change the page","browser","Changes the page in the browser.",cl("livetemplate-client.ts",1922,"updateDOM"),[
 G("y","Can the client change only these rows?","first",[("The list is not a direct part of the page","no"),("The page is behind the browser copy","no"),("The list has no HTML","no"),("The row has no data-key","no"),("A row is not one element, or it contains a list","no"),("The page does not show these rows together","no"),("The app protects this part of the page","no"),("None of these","yes: change only these rows")],"M2"),
 G("z","How does the page change?","first",[("Nothing changed","leave the page"),("The user selects a value from a list of suggestions","wait"),("No list can change only its rows","compare the full live part"),("A list has no placeholder","compare the full live part"),("A row change is not possible","compare the full live part"),("The elements around the rows do not match","compare the full live part"),("None of these","change the rows and the elements around them")],"M2")],
 "The page is equal to the HTML from Render, and what the user typed stays.",{"compares":"The page in the browser","with":"The HTML from Render","since":"M1"},"M2")

slots=[{"id":"0","name":"Title","source":"{{.Title}}"},{"id":"1","name":"Count","source":"{{len .Todos}}"},{"id":"2","name":"List","source":"{{range .Todos}}"}]
RN={1:"Write docs",2:"Review PR",3:"Ship it"}
def tree(s): return {"title":s["Title"],"count":len(s["Todos"] or []),"rows":[{"key":str(t["ID"]),"text":t["Text"],"done":t["Done"]} for t in (s["Todos"] or [])]}
T=[tree(r["state"]) for r in rec]
def D(g,rule,at=None,why=None,**k): 
    d={"group":g,"rule":f"{g}{rule}"}
    if at: d["at"]=at
    if why: d["because"]=why
    d.update(k); return d
TI,CO,LI="Title","Count","List"
def common(i):
    upd=rec[i]; n=len(T[i]["rows"])
    return {"data":{"decisions":[D("d",2,None,"State is a struct.")]},
            "build":{"decisions":[D("k",2,LI,"data-key has one value: the ID.")] if n else [],"check":{"ok":True}}}
ups=[]
def U(i,id,title,user,frame_up,stages,verdict,note=None,conn="connected"):
    down=[f for f in rec[i]["frames"] if f["dir"]=="to browser"][0]; up=[f for f in rec[i]["frames"] if f["dir"]=="to server"]
    c=common(i); c.update(stages)
    seen=[];pm=[]
    for m in rec[i]["mutations"] or []:
        k=json.dumps(m,sort_keys=True)
        if i>=2 and k in seen: continue
        seen.append(k); pm.append(m)
    ups.append({"id":id,"title":title,"user":user,"connection":conn,"verdict":verdict,"note":note,
     "clickMessage":up[0]["data"] if up else None,"clickBytes":up[0]["bytes"] if up else None,
     "reply":{"success":True,"action":down["data"]["meta"].get("action")},
     "message":down["data"],"messageBytes":down["bytes"],
     "serverCopyBefore":T[i-1] if i else None,"newTree":T[i],
     "pageBefore":rec[i-1]["pageList"] if i else None,"pageAfter":rec[i]["pageList"],"pageCorrect":rec[i]["expectedList"],"pageChanges":pm,"stages":c})
down={"decisions":[D("t",3,None,"The WebSocket is open and the queue has space.")]}
dec={"decisions":[D("o",5,None,"The message contains a tree.")]}
up3={"decisions":[D("s",3,None,"The WebSocket is open.")]}
act={"decisions":[D("m",6),D("r",5,None,"The method returned no error.")]}
whole=[{"title":None}]
U(0,"1","Open the page","The user opens the page.",None,{
 "click":None,"up":None,"action":None,
 "diff":{"decisions":[D("c",2,a,"This is the first message.") for a in (TI,CO,LI)],"check":{"ok":True}},
 "encode":{"decisions":[],"check":{"ok":True}},"retain":{"decisions":[D("p",2),D("q",5,LI,"The two rows have the same HTML.")]},"down":down,"decode":dec,
 "merge":{"decisions":[D("u",3,"Page","The browser copy is empty.")],"check":{"ok":True}},
 "render":{"decisions":[D("w",6,TI),D("w",6,CO),D("w",4,LI)],"check":{"ok":True}},
 "patch":{"decisions":[D("z",3,None,"This is the first message. The page already has the same content, and thus nothing changes.")],"check":{"ok":True}}},"correct")
U(1,"2","Add \"Ship it\"","The user types \"Ship it\" and clicks Add.",None,{
 "click":{"decisions":[D("e",4,"form","The form has the name add."),D("g",9)]},"up":up3,"action":act,
 "diff":{"decisions":[D("c",3,TI,"\"Today\" = \"Today\""),D("c",8,CO,"2 became 3."),D("c",4,LI),D("x",9,LI),D("l",3,LI,"Row 3 is not in the server copy.")],"no":[{"rule":"l1","because":"Rows 1 and 2 are still there."},{"rule":"l2","because":"The hashes of rows 1 and 2 are equal."},{"rule":"l4","because":"Row 3 is only in the new list."}],"check":{"ok":True}},
 "encode":{"decisions":[],"check":{"ok":True}},"retain":{"decisions":[D("p",4),D("q",5,LI,"The three rows have the same HTML.")]},"down":down,"decode":dec,
 "merge":{"decisions":[D("u",2,CO),D("u",1,LI),D("v",3,LI,"Row 3 goes to the end.")],"check":{"ok":True}},
 "render":{"decisions":[D("w",6,TI),D("w",6,CO),D("w",2,LI)],"check":{"ok":True}},
 "patch":{"decisions":[D("y",8,LI),D("z",7,None,"One row is new, and the count changed.")],"check":{"ok":True}}},"correct")
U(2,"3","Mark \"Review PR\" as done","The user clicks the row \"Review PR\".",None,{
 "click":{"decisions":[D("e",1,"li","lvt-on:click=\"toggle\""),D("g",9)]},"up":up3,"action":act,
 "diff":{"decisions":[D("c",3,TI,"\"Today\" = \"Today\""),D("c",3,CO,"3 = 3"),D("c",4,LI),D("x",9,LI),D("l",2,LI,"The hash of row 2 changed.")],"no":[{"rule":"l1","because":"All three rows are still there."},{"rule":"l3","because":"No row is new."},{"rule":"l4","because":"The sequence is the same."}],"check":{"ok":True},
  "waste":{"text":"The message also sends the ID and the text of row 2 again. They did not change. The server copy keeps only a hash of each row, and thus Diff cannot see which value changed.","part":"\"1\":\"2\",\"2\":\"Review PR\","}},
 "encode":{"decisions":[],"check":{"ok":True}},"retain":{"decisions":[D("p",4),D("q",4,LI,"Row 2 now contains \"(done)\".")]},"down":down,"decode":dec,
 "merge":{"decisions":[D("u",1,LI),D("v",2,LI,"Row 2 gets new values.")],"check":{"ok":True}},
 "render":{"decisions":[D("w",6,TI),D("w",6,CO),D("w",2,LI)],"check":{"ok":True}},
 "patch":{"decisions":[D("y",8,LI),D("z",7,None,"Only row 2 changed.")],"check":{"ok":True}}},"waste","24 of 128 bytes did not change")
U(3,"4","Clear done and sort","The user clicks \"Clear done and sort\".",None,{
 "click":{"decisions":[D("e",2,"button","The button has the name tidy."),D("g",9)]},"up":up3,"action":act,
 "diff":{"decisions":[D("c",3,TI,"\"Today\" = \"Today\""),D("c",8,CO,"3 became 2."),D("c",4,LI),D("x",9,LI),D("l",1,LI,"Row 2 is not in the new list.")],"no":[{"rule":"l2","because":"Rows 1 and 3 have the same values."},{"rule":"l3","because":"No row is new."},{"rule":"l4","because":"The sequence changed from 1, 3 to 3, 1. But row 2 is only in the old list, so the two lists do not have the same rows.","suspect":True}],
  "check":{"ok":False,"got":["1","3"],"want":["3","1"],"text":"The server copy with the changes has the rows 1, 3. The new tree has the rows 3, 1."}},
 "encode":{"decisions":[],"check":{"ok":True}},"retain":{"decisions":[D("p",4),D("q",5,LI,"The two rows have the same HTML.")]},"down":down,"decode":dec,
 "merge":{"decisions":[D("u",2,CO),D("u",1,LI),D("v",1,LI,"Row 2 is gone.")],"check":{"ok":False,"got":["1","3"],"want":["3","1"],"follows":"diff","text":"The browser copy has the rows 1, 3. The new tree has the rows 3, 1."}},
 "render":{"decisions":[D("w",6,TI),D("w",6,CO),D("w",2,LI)],"check":{"ok":False,"got":["1","3"],"want":["3","1"],"follows":"diff","text":"The HTML has the rows 1, 3. The correct page has the rows 3, 1."}},
 "patch":{"decisions":[D("y",8,LI),D("z",7,None,"One row is gone, and the count changed.")],"check":{"ok":True}}},"wrong","The page shows 1, 3. The correct sequence is 3, 1.")
U(4,"5","Remove all","The user clicks \"Remove all\".",None,{
 "click":{"decisions":[D("e",2,"button","The button has the name clear."),D("g",9)]},"up":up3,"action":act,
 "diff":{"decisions":[D("c",3,TI,"\"Today\" = \"Today\""),D("c",8,CO,"2 became 0."),D("c",5,LI,"The list became the text \"Nothing to do\".")],"check":{"ok":True}},
 "encode":{"decisions":[],"check":{"ok":True}},"retain":{"decisions":[D("p",4)]},"down":down,"decode":dec,
 "merge":{"decisions":[D("u",2,CO),D("u",4,LI,"A list became a usual part of the page.")],"check":{"ok":True}},
 "render":{"decisions":[D("w",6,TI),D("w",6,CO),D("w",5,LI)],"check":{"ok":True}},
 "patch":{"decisions":[D("z",3,None,"The message contains no list changes.")],"check":{"ok":True}}},"correct")

# ---- corrections after the three concept mockups ----
import copy
by={x["id"]:x for x in st}
by["build"]["valueSince"]="M2"; by["retain"]["valueSince"]="M2"
by["patch"]["check"]["since"]="M4"
by["encode"]["promise"]="The message says the same as the changes from Diff."
by["retain"]["promise"]="The server copy is the tree that the next Diff needs."
by["retain"]["checkNote"]="The check of Merge compares the server copy with the browser copy."
for x in st: x["hasDecisions"]=bool(x["ruleGroups"])
def comp(o): return json.dumps(o,separators=(",",":"),ensure_ascii=False).replace("&","\\u0026").replace("<","\\u003c").replace(">","\\u003e")
waste_part='"1":"2","2":"Review PR",'
for i,u in enumerate(ups):
    tree_b=len(comp(u["message"]["tree"]).encode()); w=0
    if i==2: w=len(waste_part)
    u["messageParts"]=[p for p in [{"label":"the first full page" if i==0 else "changes","bytes":tree_b-w},{"label":"did not change","bytes":w,"unchanged":True},{"label":"the reply to the click" if i else "the reply","bytes":u["messageBytes"]-tree_b}] if p["bytes"]]
    assert sum(p["bytes"] for p in u["messageParts"])==u["messageBytes"] and all(p["bytes"]>0 for p in u["messageParts"]),(i,u["messageParts"],len(comp(u["message"])))
    u["serverCopyForm"]={"List":"keys and a hash of each row"} if any(d["rule"]=="q5" for d in u["stages"]["retain"]["decisions"]) else {"List":"full rows"}
ups[2]["stages"]["diff"]["waste"]["since"]="M3b"
ups[3]["fault"]={"stage":"diff","rule":"l4","since":"M3b","sent":"remove row 2","notSent":"the new order 3, 1",
 "why":"Only one rule can send a new order. It said no, because it needs the same rows in both lists, and row 2 is only in the old list.",
 "later":"Core v0.39.7 corrects this: the rule now compares only the rows that stay."}
ups[4]["startNote"]="This update started with the fault of update 4 and repaired it."
stepInfo=[
 {"id":"today","label":"Today","adds":"You can read the click and the message. The code decides all the rest, and records nothing. M0, M1 and M1b add no record. M1 adds the tests that compare the page with the correct page."},
 {"id":"M2","label":"M2","adds":"The tool knows that an update is wrong, because core already makes the correct page. Diff, Retain and Change the page record each rule: yes, or no and the reason. One number connects the server record with the browser record."},
 {"id":"M3a","label":"M3a","adds":"Each slot has its name from the template. The check of Build can run."},
 {"id":"M3b","label":"M3b","adds":"The checks of Diff and Encode find the server stage with the fault. Build records its rules."},
 {"id":"M4","label":"M4","adds":"The browser stages record their rules and their values. All six checks can run."},
 {"id":"M5","label":"M5","adds":"The click, the action, the connection and the reply record their rules. The circle is complete."},
 {"id":"M6","label":"M6","adds":"This tool. Before M6, you read the same records as text. M6 adds no record."}]
since={"slotNames":"M3a","pageBefore":"M2","pageAfter":"M2","pageCorrect":"M2","verdict":"M2","messageParts":"M2","updateId":"M2"}
waste='"1":"2","2":"Review PR",'; print(len(waste))
import os
L='scratch/locations.json'
if os.path.exists(L):
    loc=json.load(open(L))
    for x in st:
        for g in x["ruleGroups"]:
            for r in g["rules"]:
                if r["id"] in loc:
                    f,l,fn,repo=loc[r["id"]]; r["code"]=(core if repo=="core" else cl)(f,l,fn)

def grp(sid,gid): return next(x for x in by[sid]["ruleGroups"] if x["id"]==gid)
def rl(gid,n): return next(r for x in st for gg in x["ruleGroups"] if gg["id"]==gid for r in gg["rules"] if r["id"]==f"{gid}{n}")
def fix(gid,n,w=None,t=None):
    r=rl(gid,n)
    if w: r["when"]=w
    if t: r["then"]=t
def R(id,w,t,code): return {"id":id,"when":w,"then":t,"code":code}
RO="internal/diff/range_ops.go"; LC="livetemplate-client.ts"
fix("d",1,"It is an empty pointer (nil)")
fix("k",3,"The key is inside an {{if}} or {{with}} in the row","use the key of that element")
fix("x",2,"The template of the rows changed, and the server copy has full rows")
fix("x",3,"The code cannot read the key of a row")
fix("x",7,"The HTML of a row changed outside each {{if}}")
fix("x",8,"A list inside a row must be sent in full")
fix("e",1,"The element has an lvt-on attribute for this event (focus and hover do not work)")
fix("e",4,None,"use lvt-form:action, or the name of the button or the form")
fix("g",4,"The user drags something inside the same element")
fix("g",7,"The element sent this action a short time ago (throttle)")
fix("g",8,"The element waits for a pause (debounce)","send the last event after the pause")
fix("s",1,"The client connects to this page for the first time")
fix("s",2,"The client uses only HTTP")
fix("s",4,"The WebSocket is not open")
fix("o",3,"It is an error with a code")
fix("u",4,"The new part has its own HTML, and a slot or a list of the old part is gone")
fix("u",5,None,"change what the message contains, and keep the rest")
fix("w",3,"The value is null")
fix("y",3,"The client does not know the HTML of a row")
fix("z",2,"The focus is in a field with a list of suggestions","do not change the page until a later update")
fix("r",2,None,"keep the old data, and reply with success")
def swap(gid,i,j):
    gg=next(x for s_ in st for x in s_["ruleGroups"] if x["id"]==gid)["rules"]; gg[i-1],gg[j-1]=gg[j-1],gg[i-1]
swap("r",1,2); swap("y",2,3)
grp("up","s")["rules"].insert(0,R("s0","The form contains a file","send an HTTP request",cl("dom/event-delegation.ts",709,"setupEventDelegation")))
grp("up","s")["rules"].append(R("s5","The client connects again, and has no WebSocket at this moment","lose the message",cl(LC,1308,"send")))
grp("diff","c")["rules"].insert(0,R("c0","This is the first update","do not compare, and send the full tree",core("template.go",2222,"buildTreeAndTitle")))
grp("retain","p")["rules"].insert(0,R("p0","The template returns an error","keep the old copy, and send no message",core("template.go",1839,"generateDiffBasedTree")))
grp("retain","q")["title"]="Before the next update, can the copy of the list use less memory?"
by["build"]["ruleGroups"].insert(0,{"id":"n","title":"Does the list have rows?","mode":"first","since":"M3b","rules":[
 R("n1","The list is empty","build the {{else}} part",core("internal/parse/range.go",77,"handleEmptyRange")),
 R("n2","None of these","build each row",core("internal/parse/range.go",30,"handleRange"))]})
by["diff"]["ruleGroups"].append({"id":"j","title":"Which values of a changed row does the server send?","mode":"first","since":"M2","rules":[
 R("j1","The server copy has only a hash of the row","send all the values of the row",core(RO,496,"generateStreamUpdateOps")),
 R("j2","The server copy has the full row","send only the values that changed",core(RO,324,"generateKeptItemUpdateOps"))]})
by["encode"]["ruleGroups"].append({"id":"i","title":"Does the same HTML occur more than one time in the message?","mode":"first","since":"M3b","rules":[
 R("i1","Yes","write it one time, and use a number in each location",core("internal/send/statics.go",54,"InternStatics")),
 R("i2","None of these","write the HTML in its location",core("internal/send/statics.go",54,"InternStatics"))]})
by["patch"]["ruleGroups"].append({"id":"h","title":"Can the client change this element?","mode":"first","since":"M4","rules":[
 R("h1","The app protects the element","leave it as it is",cl(LC,2207,"updateDOM")),
 R("h2","The focus is in this field","leave it as it is",cl(LC,2368,"updateDOM")),
 R("h3","The user changed the field, and the server sends the same value as before","keep what the user typed",cl(LC,2379,"updateDOM")),
 R("h4","None of these","change the element",cl(LC,2379,"updateDOM"))]})
for u in ups:
    us=u["stages"]
    us["decode"]["decisions"]=[D("o",5,None,"The message is an update of the page.")]
    rows=len(u["newTree"]["rows"])
    us["build"]["decisions"].insert(0,D("n",2 if rows else 1,LI,f"The list has {rows} rows." if rows else "The list has no rows."))
    us["encode"]["decisions"]=[D("i",1 if "S" in u["message"]["tree"] else 2)]
ups[0]["stages"]["diff"]["decisions"]=[D("c",0,None,"The server has no copy yet.")]
ups[0]["stages"]["merge"]["decisions"]=[D("u",2,TI),D("u",2,CO),D("u",3,LI,"The browser copy is empty.")]
ups[0]["stages"]["patch"]["decisions"]=[D("z",3,None,"The message contains the full page, and no list changes. The content of the page is already the same.")]
ups[2]["stages"]["diff"]["decisions"].append(D("j",1,LI,"The copy of the list became smaller before this update."))
ups[4]["stages"]["diff"]["decisions"][-1]["because"]="The list became the {{else}} part, and this part has different HTML."
ups[4]["serverCopyForm"]={"List":"the {{else}} part"}
for i in (1,3,4): ups[i]["stages"]["patch"]["decisions"].append(D("h",4,CO,"The paragraph is not a field."))
for i,m in {1:{"l1":(463,"generateStreamRemovalOps"),"l2":(485,"generateStreamUpdateOps"),"l3":(719,"generateInsertionOps"),"l4":(258,"GenerateRangeStreamOperations")},
            2:{"l1":(463,"generateStreamRemovalOps"),"l2":(485,"generateStreamUpdateOps"),"l3":(719,"generateInsertionOps"),"l4":(258,"GenerateRangeStreamOperations")},
            3:{"l1":(686,"generateRemovalOps"),"l2":(320,"generateKeptItemUpdateOps"),"l3":(719,"generateInsertionOps"),"l4":(172,"GenerateRangeDifferentialOperations")}}.items():
    x=ups[i]["stages"]["diff"]
    for d in x["decisions"]+x["no"]:
        if d["rule"] in m: d["code"]=core(RO,*m[d["rule"]])
F=json.load(open('scratch/fixes.json'))
stepInfo=F["stepInfo"]
for sid,o in F["stages"].items():
    for k,v in o.items():
        if k=="check": by[sid]["check"].update(v)
        elif k!="ruleGroups": by[sid][k]=v
for n,r in F["stages"]["merge"]["ruleGroups"]["v"]["rules"].items(): rl("v",n[1:])["when"]=r["when"]
ups[2]["stages"]["diff"]["waste"].update(rule="j1",text="The old server copy had only a hash of each row. Thus, Diff cannot see which value changed, and it sends all the values of the row.",code=core(RO,496,"generateStreamUpdateOps"))
ups[3]["stages"]["diff"]["check"]["text"]=F["updates"]["4"]["stages"]["diff"]["check"]["text"]
ups[3]["fault"].update(F["updates"]["4"]["fault"])
for u in ups: u["pageChangesRecorded"]=u["id"]!="1"
since["unchangedBytes"]="M3b"
out={"about":{"app":"A small todo app","recordedWith":"core v0.39.6 and client v0.39.6, in Chrome, on 2026-12-20","recorded":["clickMessage","clickBytes","message","messageBytes","reply","newTree","pageBefore","pageAfter","pageCorrect","pageChanges"],"writtenByHand":F["about"]["writtenByHand"],"calculated":F["about"]["calculated"],"bug":"https://github.com/livetemplate/livetemplate/issues/622"},
 "template":"<h1>{{.Title}}</h1>\n<p>{{len .Todos}} to do</p>\n<ul>\n  {{range .Todos}}\n  <li data-key=\"{{.ID}}\" data-id=\"{{.ID}}\" lvt-on:click=\"toggle\">{{.Text}}{{if .Done}} (done){{end}}</li>\n  {{else}}\n  <li class=\"empty\">Nothing to do</li>\n  {{end}}\n</ul>","slots":slots,
 "connectionStates":["not connected","connecting","connected","HTTP only","lost","connecting again"],
 "steps":[x["id"] for x in stepInfo],"stepInfo":stepInfo,"since":since,"stages":st,"updates":ups}
json.dump(out,open('livetemplate/.worktrees/update-flow-doc/docs/plans/update-flow/mockup/trace.json','w'),indent=1,ensure_ascii=False)
# integrity
for x in st:
    for gg in x["ruleGroups"]: 
        for r in gg["rules"]: assert "code" in r,r

ids={r["id"] for s in st for g in s["ruleGroups"] for r in g["rules"]}
for u in ups:
    for s in st:
        x=u["stages"].get(s["id"])
        if x:
            for d in x["decisions"]: assert d["rule"] in ids,d
            for d in x.get("no",[]): assert d["rule"] in ids
print(sum(len(g["rules"]) for s in st for g in s["ruleGroups"]),"rules",len(st),"stages")
