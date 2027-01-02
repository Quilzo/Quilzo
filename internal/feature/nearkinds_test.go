// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"slices"
	"strings"
	"testing"
)

// What people of every age and trade say when somebody asks what they would
// like to make, the way they say it and the way they spell it, by the
// beginning that is right for them.
var saidBy = map[string][]string{
	"restaurant": {
		"something to eat after the match", "A web app for my small bakery", "a website for my bakery with the opening hours", "I run a little cafe by the sea",
		"we have a pub and want people to see the menu", "my mums resturant", "website for our restuarant in Pokhara",
		"cakes for birthdays and weddings", "my cakes for birthdays and weddings, with pictures and prices",
		"I bake bread and sell it on saturdays", "pizza place", "a page for our food truck", "food van menu", "icecream shop",
		"my momo shop", "an online page for a tea room", "fish and chips shop", "kebab takeaway with prices",
		"I make lunch for offices", "the coffe shop on the corner", "our wine bar needs a site", "sandwich shop webpage",
		"a beer garden", "a bakry", "we cook for parties", "sushi",
		"my grandmas pancake house", "we sell hot dogs at the station", "Pizzaria Roma", "a place to eat in the old town",
		"vegetarian lunch place", "our family restaurant since 1970", "cheese cakes to order", "chocolates I make by hand",
		"I have a small coffe roastery", "we bring hot meals to old people", "a bar with live music", "cup cakes", "chinese food",
		"a brewery", "tea house on the trek to Everest", "donuts", "grandads fish restaurant", "soup kitchen menu",
		"my dumpling stall", "we roast coffee", "I make jam and pickles", "wedding cakes", "a canteen for a school",
		"the village inn", "a steak house", "salads and wraps", "a juice bar in the gym", "restorant italiano",
		"my wife makes samosas", "we sell icecream from a van", "a menu for my chippy", "curry house in Bradford", "a creperie",
		"I do catering", "a cookery stall at the market", "biscuits and buns I bake at home", "a smoothie bar", "our cafeteria",
		"small noodle bar in Kathmandu", "a tapas place", "pudding club cafe", "a place for breakfast", "an ice cream parlour",
		"my brother has a burger van", "we make pies", "a tuck shop", "craft beer pub", "a cocktail bar", "lunch boxes for workers",
		"my aunties kitchen", "a bistro", "fudge and sweets", "the cake shop on our street",
		"My husband and I run a small place where people come for soup and bread", "i want a page for my moms cookies",
		"we have a tiny bar near the harbour", "homemade lemonade stand", "a site were people can see what we cook today",
		"resturant menue", "my sister sells cinnamon rolls", "a page with our menu and the opening hours",
		"our wine cellar does tastings", "a vegan lunch counter", "tea and scones at the old station", "we deliver pizzas",
	},
	"shop": {
		"our flower shop", "florist", "a shop that sells shoes", "I sell honey from my bees", "secondhand clothes shop",
		"a farm shop", "I sell eggs", "a pharmacy", "bookshop", "my shop for wool", "a wool shop", "fire wood for sale",
		"my toy shop", "gold shop", "antique clocks for sale", "my vegetable stand", "mobile phone shop",
		"a shop for fishing gear", "a garden centre", "a music shop", "my shop for school uniforms",
		"an online shop for candles", "a little shop with things from Nepal", "our pharmcy in the village", "used furniture",
		"my farm sells milk", "goat milk and cheese from our farm", "I want to sell my handmade soap",
		"an online store for t-shirts", "clothes", "gifts", "we sell carpets from Kathmandu", "a web shop",
		"I sell second hand clothes", "vintage dresses for sale", "a shop", "selling my old things",
		"plants and pots for sale", "a small grocery", "an online store", "our butcher shop",
		"a stationery shop near the school",
	},
	"business": {
		"I build websites for people", "a website for my hairdressing salon", "hairdreser", "I cut hair at home", "a plumber needs a website", "plummer",
		"I walk dogs in my area", "dog walker", "a web page for my window cleaning", "I mend bikes", "bike repair shop",
		"my dad fixes cars", "garage", "an app for my taxi", "I teach piano", "piano lessons for children", "maths tutor",
		"my nail studio", "a massage practice", "yoga classes in the village hall", "babysitting", "I look after children",
		"gardening for old people", "I mow lawns", "an electrican", "a homepage for a carpenter", "removals and storage",
		"I do peoples tax", "a law firm", "a dentist", "a vet for small animals", "a tailor", "my sewing repairs",
		"guest house with three rooms", "bed and breakfast", "a holiday flat to rent", "driving school", "cleaning lady",
		"computer help for seniors", "I paint houses", "handyman", "roofing", "translation services", "tattoo studio",
		"a barber", "a small hotel in the mountains", "trekking guide in Nepal", "photocopy and print shop", "pet sitter",
		"physio", "swimming lessons", "I repair watches", "I sharpen knives", "a laundry", "ice skating lessons",
		"I clean swimming pools", "shoe mender", "sowing machine repairs", "I give english lessons", "my hair salon in Lagos",
		"car wash", "rent a boat", "a campsite by the lake", "I drive people to the airport", "a small building company",
		"I fix phones", "marriage counselling", "horse riding lessons", "we rent out a cottage", "an optician",
		"solar panels", "an estate agent", "house keeping", "I do nails", "a tyre shop", "I wash cars",
		"sewing and alterations", "a locksmith 24 hours", "a homestay in Nepal", "physiotherapist", "I groom poodles",
		"lawn mowing", "a nursing home", "chimney sweep", "moving company", "I install kitchens", "a nail bar",
		"bicycle rental", "I fix roofs", "electrical work", "tyres and oil change", "math teacher", "guitar teacher",
		"a pony yard", "wedding dresses to hire", "a mobile hairdresser", "I clean houses", "interior decorating",
		"a travel agent", "a print shop for t-shirts", "horse shoeing", "dog training", "cat hotel", "childcare at home",
		"my uncles farm", "fitting curtains", "delivering parcels", "a small factory for bricks",
		"computer lessons for old people", "I am a decorator", "my wifes beauty salon", "I do odd jobs", "upholstery",
		"I tune pianos", "a funeral director", "accountant", "lawn care", "a launderette", "my brothers garage",
		"I rent out tents", "tailoring", "dog grooming", "a kennel", "ironing service", "a nursery that sells plants",
		"a hostel", "I teach chess to kids", "driving lessons", "a scaffolder", "hearing aids", "tree surgeon", "bike hire",
		"a tiler", "we deliver oil", "massage at home", "a car dealer", "an acupuncturist", "makeup artist",
		"eyebrows and lashes", "a chiropodist", "a pawn shop", "drainage", "a yoga teacher", "french tutor",
		"I am 72 and repair clocks", "my mother does peoples hair at home", "we fix washing machines",
		"I give swimming lessons to babys", "a page for my driving scool", "I clean offices at night", "we put up fences",
		"a mobile foot clinic", "I would like more customers for my painting and decorating", "house sitting",
		"a letting agency", "I am an eletrician in Leeds", "we move pianos", "I teach old people how to use a phone",
		"riding holidays", "I make curtains for people", "dentists practice", "my brother is a mechanik", "cooking lessons",
	},
	"portfolio": {
		"my paintings", "I want to show my drawings", "a site for my photos", "photografer", "wedding photographer",
		"I take pictures of animals", "pots that I make", "a potter", "I knit jumpers and want to show them", "my poems",
		"a page for my short stories", "I am an artist", "artist portfolio", "website for an illustrator", "my wood carvings",
		"jewellery that I make myself", "my art from school", "I write books", "architect", "graphic designer",
		"a place to show the quilts I sewed", "my films", "fotos of my garden", "my lego models", "a blog about my travels",
		"my music and my songs", "a cv", "my resume for jobs", "I make videos",
		"water colours", "a place for my photographs", "my sketchbook", "I do calligraphy", "the book I wrote", "I play the violin",
		"my band", "my crochet animals", "wooden toys that I carve", "pictures of birds", "pictures of my travels to India",
		"show my school project", "a diary", "songs I wrote", "tapestries", "my stamp collection", "photos of my grandchildren",
		"recipes from my grandmother", "my knitting patterns", "interior designer", "a dancer", "stained glass windows",
		"minecraft buildings I made", "my daughters drawings", "portraits in oil", "I sing", "stories for children I wrote",
		"my photo album from the army", "funny pictures", "pottery", "hand made bags", "things I made from wood",
		"my garden through the year", "my life story", "trains I build", "dolls clothes that I sew", "graffiti",
		"my job application", "a street photographer", "my baking photos",
		"my watercolour paintings", "a page of my drawings for my family", "my sculptures", "I am a singer", "cartoons I draw",
		"photographs of trains", "things I knitted", "a sewing blog", "my travel diary", "a novelist", "I write poetry",
		"a filmmaker", "my photography", "my grandads paintings", "an actor", "my designs", "embroidery", "wedding photos I took",
		"my embroidery and quilts", "a tattoo artist who draws", "comics", "my ceramics", "I want to show off my drawings",
		"my collection of old cameras", "my baking blog",
		"i draw dragons and want to show them", "a place for all the photos I took in the war",
		"my grandsons want to read my stories", "website to show my pottry", "I make birdhouses out of old wood",
		"my wife makes beautiful quilts", "a page about the book I am writing", "somewhere to put my songs",
		"I am looking for a job and want to show what I can do", "my daughter paints horses", "fotografs of old tractors",
		"I make tiny clay animals", "my poems about the sea", "I am a student of architecture",
	},
	"community": {
		"our choir", "a website for the village choir", "the football club", "my sons football team", "a church page",
		"our school class", "scout group", "the allotment association", "chess club", "neighbours helping each other",
		"a charity for street dogs", "animal rescue", "a page for our village", "parents group", "a mother and baby group",
		"the volunteer fire brigade", "our monastery", "a temple", "a mosque", "gardening club", "senior citizens group",
		"a knitting circle", "the local history society", "help for refugees", "nursery school", "the tenants in our house",
		"a book club", "self help group", "a youth club", "a womens group in my town",
		"the womens choir of Leeds", "our running club", "the parish council", "a residents association", "a dog rescue",
		"the brownies", "basketball team", "an amateur theatre group", "our street", "friends of the library", "a cat shelter",
		"bell ringers", "a model railway club", "a food bank", "prayer group", "the rotary club", "class 4b", "help the homeless",
		"the hunting club", "bowling club", "the over sixties club", "womens football", "brass band", "friends of the park",
		"our local church", "a support group for widows", "a carnival club", "the beekeepers association", "the school parents",
		"a group of hikers", "tennis club", "a buddhist centre", "a sewing circle", "villagers for a new bridge", "sunday school",
		"sikh temple", "a tree planting group",
		"our allotment", "the football team under 11", "a rugby club", "the girl guides", "st marys church", "a playgroup",
		"our village hall", "ramblers", "veterans club", "womens institute", "a cricket club", "my daughters dance group",
		"save the local pool", "parent teacher association", "a charity for hedgehogs", "the neighbourhood watch", "the gurdwara",
		"a bible study group", "ladies choir", "a refugee charity", "our orchestra", "a cycling club", "pensioners club",
		"friends of the castle", "the swimming club",
		"we are a group of mums who meet on fridays", "the village wants a page with news", "a page for the scouts",
		"our temple comittee", "we look after stray cats", "the old boys football team", "a page for my class",
		"people who want to save the old mill", "our bowls club", "the parents of the kindergarden", "our little church on the hill",
		"volunteers who visit lonely people", "the choir needs a new home page", "a club for people who like trains",
	},
	"event": {
		"we open the new bridge", "our wedding", "my daughters wedding in june", "a birthday party", "grandpas 80th birthday", "the school fair",
		"summer festival", "a concert in the church", "our family reunion", "a fun run", "a christmas market",
		"a quiz night", "a flea market on sunday", "invitation to my party", "an exhibition opening", "open day at the farm",
		"a jazz festival", "the village fete", "a conference about bees", "a charity run", "class reunion 1975",
		"a baby shower", "our golden wedding anniversary", "theatre play", "funeral of my uncle",
		"my sisters hen party", "moms 60th", "wedding of Anna and Tom", "a village festival", "the garden party", "a car boot sale",
		"gradution party", "our silver wedding", "the big run on sunday", "a science fair", "the carol concert", "a poetry evening",
		"christening of our baby", "a bike race", "retirement party", "a sponsored walk", "halloween party", "easter egg hunt",
		"our house warming", "a dance night", "my moms surprise party", "the spring fair", "our engagement", "street party",
		"a charity dinner", "the dog show", "the wedding of my son", "a swimming race", "a talk about birds", "harvest festival",
		"our big day", "pensioners christmas party", "open garden weekend", "baby naming ceremony", "a film night",
		"my 70th birthday", "grandma is turning 90", "sports day", "a bake sale on saturday", "our wedding party in May",
		"a leaving party", "a new years eve party", "the summer fayre", "a raffle night", "my bar mitzvah",
		"a reunion of old friends", "charity bike ride", "diwali celebration", "a memorial for my dad", "the school play",
		"a marathon", "an art fair", "the nativity play", "graduation", "a picnic for the whole street", "bonfire night",
		"a book launch", "the village show", "our ruby wedding", "a bingo evening",
		"we are getting married in august", "my granddaughter is having a baby shower", "a page for the summer party at school",
		"the opening of our new hall", "a day out for the whole family", "our village fair on the first of may",
		"inviting people to my birthday", "a concert for charity", "our big wedding in Pokhara", "santa run",
	},
	"product": {
		"a game I made", "my computer game", "an app that counts steps", "I invented a bottle opener", "software for dentists",
		"a phone app for learning words", "my invention", "a new kind of bicycle lamp", "a program that sorts photos",
		"a gadget for the kitchen", "a board game I invented", "a plugin for music programs",
		"my mobile game", "I made a game with my brother", "an app to remember my pills", "a robot I built", "a timer app",
		"my new mouse trap", "an alarm clock that makes coffee", "a quiz app", "a tool for knitters", "our software",
		"an app for shopping lists", "my science invention", "a puzzle game", "a smart lamp", "a chess program",
		"a computer program for shops", "card game", "a chrome extension", "an online tool to split bills",
		"a game about dragons", "an app for my phone", "my invention for opening jars", "an app to learn guitar", "a browser game",
		"software that prints labels", "a minecraft mod", "a maths game for kids", "a small gadget I built", "my startup app",
		"a toy I invented", "an ios app", "a tool that counts words", "a spreadsheet program", "an android game",
		"I built a little robot and want to sell it", "a game where you catch fish", "my son wrote a program for school timetables",
		"an app that tells you when to water plants", "a new kind of walking stick", "a website about my video game",
		"software for hairdressers", "a gadget that finds your keys", "our app for bus times",
	},
}

// What none of the beginnings is for. What is near is offered all the same,
// and every beginning is one press away: nobody is told that theirs is found.
var fitsNone = []string{
	"a web app", "a website", "something nice", "hello", "I do not know", "my homepage please", "for my grandchildren",
	"an online page", "I want to make a web site", "asdf", "", "a page", "internet", "खुल्ने समय",
	"my cat", "my family tree", "the weather", "my grandmother", "holidays", "a shopping list", "homework",
}

// What it cannot do: the right one is not among those it offers. Each is one
// press further, since every beginning stands below the few that are near. One
// that is understood some day fails here, and then goes to the others above.
var notUnderstood = map[string]string{
	"I look after peoples gardens when they are away": "business",
	"dinner for the old class":                        "event",
	"my nan is the best at knots":                     "portfolio",
	"I can get rid of wasps":                          "business",
	"I thought of a better umbrella":                  "product",
}

func TestTheRightBeginningIsGuessedOrOffered(t *testing.T) {
	total, first, sureOnes := 0, 0, 0
	for want, all := range saidBy {
		for _, said := range all {
			total++
			near, sure := NearKinds(said)
			var names []string
			for _, k := range near {
				names = append(names, k.Name)
			}
			if len(names) > 3 || sure && len(names) != 1 {
				t.Errorf("%q: %v offered, sure is %v", said, names, sure)
			}
			if sure {
				sureOnes++
			}
			if len(names) > 0 && names[0] == want {
				first++
			}
			if !slices.Contains(names, want) {
				t.Errorf("%q is for %s: offered %v, sure is %v", said, want, names, sure)
			}
		}
	}
	if total < 120 {
		t.Errorf("only %d sentences", total)
	}
	t.Logf("%d sentences: %d have the right one first, %d are sure", total, first, sureOnes)
	for said, want := range notUnderstood {
		if near, _ := NearKinds(said); slices.ContainsFunc(near, func(k SiteKind) bool { return k.Name == want }) {
			t.Errorf("%q is understood now: %s is offered", said, want)
		}
	}
	for _, said := range fitsNone {
		if near, sure := NearKinds(said); sure {
			t.Errorf("%q is taken for %s", said, near[0].Name)
		}
	}
}

// What is said decides, and not one word of it that means something else
// there: where it is, what it is made for, how it gets to people, or a word
// that only looks like another.
func TestOneWordOfItDoesNotDecide(t *testing.T) {
	for said, want := range map[string]string{
		"five rooms above our restaurant":              "business",
		"an app that waters the plants in a hotel":     "product",
		"a house painter":                              "business",
		"henna artist for brides":                      "business",
		"cakes with home delivery":                     "restaurant",
		"vegetables from our farm, pickup or delivery": "shop",
	} {
		if near, _ := NearKinds(said); len(near) == 0 || near[0].Name != want {
			t.Errorf("%q is for %s, and %s is offered", said, want, offeredAs(near))
		}
	}
	// A thing nobody knows here is asked about, whatever else is said of it.
	for _, said := range []string{"ginger from our field", "a zarf for the garden", "kitchen tables", "a newsletter about hotels"} {
		if near, sure := NearKinds(said); sure {
			t.Errorf("%q is taken for %s without asking", said, near[0].Name)
		}
	}
}

func offeredAs(kinds []SiteKind) (names []string) {
	for _, k := range kinds {
		names = append(names, k.Name)
	}
	return names
}

// Each beginning is found by every name it is offered under, as the person
// reads it there, and the word alone is enough to be sure.
func TestABeginningIsFoundByItsNames(t *testing.T) {
	for _, k := range SiteKinds() {
		if k.Name == "app" {
			continue
		}
		if len(k.Names) < 3 {
			t.Errorf("%s has %d names", k.Name, len(k.Names))
		}
		for _, name := range k.Names {
			for _, said := range []string{name, strings.ToUpper(name), "a web app for my " + strings.ToLower(name), "website: " + name + "!"} {
				if near, sure := NearKinds(said); !sure || near[0].Name != k.Name {
					t.Errorf("%q is not sure to be %s: %v, %v", said, k.Name, near, sure)
				}
			}
		}
	}
}

// What a web app is called everywhere says nothing of what it is for.
func TestTheWordsForAWebAppSayNothing(t *testing.T) {
	for _, said := range []string{"web app", "a webapp", "a web-app", "a website", "a web site", "my home page", "an internet page", "a page online", "an app for the internet"} {
		if near, sure := NearKinds(said); sure || slices.ContainsFunc(near, func(k SiteKind) bool { return k.Name == "product" }) && !strings.Contains(said, "app") {
			t.Errorf("%q: %v, %v", said, near, sure)
		}
	}
}
