// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package icons

// words are what each icon is called by somebody looking for one: what is on
// it, and what it is often used for.
var words = map[string]string{
	"accessibility_new": "Person with open arms", "account_balance": "Bank or museum", "add_circle": "Plus", "analytics": "Chart",
	"apartment": "Building", "arrow_forward": "Arrow", "article": "Page of words", "auto_awesome": "Sparkles", "bolt": "Lightning",
	"brush": "Paint brush", "build": "Spanner", "calendar_month": "Calendar", "call": "Telephone", "campaign": "Megaphone",
	"celebration": "Party", "chat": "Speech bubble", "check_circle": "Tick", "cloud": "Cloud", "cloud_upload": "Cloud with an arrow",
	"code": "Code", "description": "Sheet of paper", "devices": "Computer and telephone", "directions_car": "Car", "done_all": "Two ticks",
	"download": "Download", "eco": "Leaf", "edit": "Pencil", "encrypted": "Shield with a lock", "favorite": "Heart",
	"fingerprint": "Fingerprint", "fitness_center": "Weights", "flight": "Aeroplane", "folder": "Folder", "forum": "Two speech bubbles",
	"gavel": "Judge's hammer", "groups": "Group of people", "handshake": "Handshake", "health_and_safety": "Shield with a cross", "history": "Clock going back",
	"home": "House", "image": "Picture", "insights": "Line with stars", "inventory_2": "Parcel", "key": "Key", "language": "Globe with lines",
	"lightbulb": "Light bulb", "local_cafe": "Cup of coffee", "local_shipping": "Delivery van", "location_on": "Place on a map", "lock": "Padlock",
	"mail": "Letter", "map": "Map", "menu_book": "Open book", "mic": "Microphone", "music_note": "Music",
	"notifications": "Bell", "open_in_new": "Arrow out of a box", "palette": "Paint palette", "payments": "Money", "person": "Person",
	"pets": "Paw", "photo_camera": "Camera", "psychology": "Head with ideas", "public": "Globe", "receipt_long": "Receipt",
	"recycling": "Recycling", "redeem": "Present", "restaurant": "Knife and fork", "rocket_launch": "Rocket", "savings": "Piggy bank",
	"schedule": "Clock", "school": "Graduation hat", "science": "Laboratory glass", "search": "Magnifying glass", "security": "Shield in two halves",
	"sell": "Price tag", "settings": "Cog wheel", "shield": "Shield", "shopping_cart": "Shopping trolley", "smart_toy": "Robot",
	"space_dashboard": "Panels", "speed": "Speedometer", "star": "Star", "stop_circle": "Stop", "storefront": "Shop",
	"sunny": "Sun", "support_agent": "Person with a headset", "sync": "Arrows in a circle", "terminal": "Command window", "thumb_up": "Thumb up",
	"translate": "Two languages", "trending_up": "Line going up", "tune": "Sliders", "verified": "Seal with a tick", "videocam": "Film camera",
	"visibility": "Eye", "volume_up": "Loudspeaker", "warning": "Warning", "water_drop": "Drop of water", "wifi": "Wireless", "workspace_premium": "Medal",
}

// also are the other words somebody may look for one by.
var also = map[string]string{
	"accessibility_new": "disabled access welcome everybody people yoga body", "account_balance": "money law government court history finance columns temple",
	"add_circle": "more add new extra health", "analytics": "graph numbers report growth results statistics", "apartment": "flat office hotel city house property tower",
	"arrow_forward": "next right go forward", "article": "news blog post story text writing", "auto_awesome": "magic new clean cleaning shiny special stars",
	"bolt": "fast electric electrician power energy quick flash", "brush": "painting painter decorating art artist wall",
	"build": "repair fix tool tools mechanic plumber plumbing wrench work", "calendar_month": "date day dates booking appointment event events month week diary",
	"call": "phone ring mobile number contact", "campaign": "news announcement advert advertising marketing loud offer", "celebration": "birthday wedding event fun balloon festival confetti",
	"chat": "message talk text comment question", "check_circle": "yes done right correct included approved ok", "cloud": "weather sky online storage", "cloud_upload": "upload online backup",
	"code": "computer programming software developer website", "description": "document form file contract paper", "devices": "phone laptop screen website app",
	"directions_car": "taxi drive driving garage vehicle parking lift ride", "done_all": "checked finished complete yes", "download": "save get file",
	"eco": "plant green garden gardening nature organic vegetarian vegan tree environment", "edit": "write writing draw change sign", "encrypted": "safe secure private lock",
	"favorite": "love like care charity wedding favourite", "fingerprint": "identity personal security", "fitness_center": "gym sport exercise training strong dumbbell fitness",
	"flight": "plane travel holiday trip airport fly", "folder": "files documents", "forum": "talk discussion conversation group meeting", "gavel": "law lawyer legal court auction",
	"groups": "team family community club staff together", "handshake": "deal agreement partner trust welcome hands",
	"health_and_safety": "health medical doctor clinic hospital insurance care nurse pharmacy", "history": "past time old years experience since again",
	"home": "building family estate house property rent", "image": "photo gallery photograph landscape", "insights": "ideas growth graph",
	"inventory_2": "box package stock storage delivery product goods", "key": "rent room hotel open locksmith access", "language": "world international website internet countries",
	"lightbulb": "idea lamp electric light bright", "local_cafe": "tea drink mug café breakfast hot coffee", "local_shipping": "truck lorry transport moving removal shipping free",
	"location_on": "pin address where find here directions", "lock": "safe secure private closed security", "mail": "email envelope post message write contact",
	"map": "directions route travel area where", "menu_book": "read reading library learn study recipe school lesson", "mic": "voice sing singing podcast record karaoke speak",
	"music_note": "song sound concert band dance instrument lesson", "notifications": "reminder alarm ring news alert", "open_in_new": "link external",
	"palette": "art colour color design paint artist craft", "payments": "cash pay price cost note cheap", "person": "man woman human user me owner contact customer",
	"pets": "dog cat animal animals vet puppy kitten", "photo_camera": "photo photography picture photographer", "psychology": "mind thinking brain idea counselling therapy",
	"public": "world earth international planet countries", "receipt_long": "bill invoice paid tax accounting accountant", "recycling": "environment green waste reuse rubbish",
	"redeem": "gift voucher birthday wrapped surprise christmas", "restaurant": "food eat eating dinner lunch meal meals cooking cook menu kitchen fork",
	"rocket_launch": "start space fast new launch", "savings": "money save bank cheap", "schedule": "time hours open opening watch late hour minutes",
	"school": "education student university learn course teacher teaching", "science": "chemistry test laboratory lab research", "search": "find look", "security": "guard safe protect",
	"sell": "price sale offer discount label cost", "settings": "gear machine engine technical", "shield": "safe protect guarantee insurance",
	"shopping_cart": "buy shop order basket cart supermarket", "smart_toy": "ai machine toy assistant", "space_dashboard": "layout screen", "speed": "fast quick performance",
	"star": "best favourite review quality rating excellent", "stop_circle": "end finish", "storefront": "store market bakery boutique counter",
	"sunny": "summer weather day light warm outdoor holiday solar", "support_agent": "help call centre service customer", "sync": "again renew refresh repeat return",
	"terminal": "computer programming", "thumb_up": "like good yes recommend", "translate": "language words interpreter speak", "trending_up": "growth more better success profit",
	"tune": "adjust options settings", "verified": "approved certified quality trusted official guarantee", "videocam": "video film movie cinema",
	"visibility": "see look optician glasses view", "volume_up": "sound speaker music noise loud", "warning": "danger careful attention",
	"water_drop": "plumber plumbing rain clean wash washing laundry", "wifi": "internet signal wi-fi connection", "workspace_premium": "award prize winner best certificate",
}

// Also are more everyday words that find an icon, "" for one not in the set.
func Also(name string) string { return also[name] }

// Words is what an icon is called in everyday words, "" for one not in the set.
func Words(name string) string { return words[name] }
