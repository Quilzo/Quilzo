// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/privacy"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/theme"
)

// Building a whole site from a sentence.
//
// The site builder writes a site package (site.go): the site's name and
// look, its pages, its menus, a contact form, a privacy page and a question
// box that answers from the site's own pages. It is then read, approved and
// installed like any other package, so a whole site is one decision that
// can be taken back as one.
//
// It works the same way with a model or without one. Without one, the kind
// of site picks the pages and the sections on them. With one, the model
// rewrites that start for the brief, and its answer is read back through
// the same checks as any draft and put right where it can be (RepairSite).
// Either way the result is a declaration: content blocks this program
// already runs and has tested, never code.
//
// The builder never makes up a fact. Where a page needs a price, an
// address, opening hours, a date, somebody's name or words, or a figure,
// and the brief does not give it, the page says [[what goes here]]
// (internal/section/fill.go). The card counts them, `quilzo site fill` and
// the Fill in screen write them in, and the publish gate refuses a page
// that still holds one.
//
// The privacy page is written from what the package collects, not by the
// model: every form, what it asks for, why, on what basis and for how long,
// and what the question box keeps. It is rewritten whenever the site is,
// so it says what the site does.

// SiteBrief is what somebody asks for when they ask for a site.
type SiteBrief struct {
	// Description is what the site is for, in their words.
	Description string `json:"description"`
	// Name is what the site is called. A model may suggest one when this is
	// empty; without a model it is needed.
	Name string `json:"name,omitempty"`
	// Kind is one of SiteKinds; empty is read from the description.
	Kind string `json:"kind,omitempty"`
	// Colour and Style are the look, when the person chose one.
	Colour string `json:"colour,omitempty"`
	Style  string `json:"style,omitempty"`
	// Scheme is the colour schemes the site is drawn in, when the person
	// chose: both, dark or light.
	Scheme string `json:"scheme,omitempty"`
	// How is how the person wants such work done: the skills they named
	// (internal/skill), as they are shown to a model.
	How []string `json:"-"`
	// Own is a design they bring (sitedesign.go), and Design the look that
	// was decided, which whoever writes the pages keeps.
	Own    *OwnDesign `json:"-"`
	Design *Design    `json:"-"`
	// InPlaceOf is the site package whose next version it is, the one
	// installed, when it is to take that one's place.
	InPlaceOf string `json:"-"`
	// PagesOnly is a site that goes online as finished pages, with nothing
	// there to answer a visitor (pagesonly.go).
	PagesOnly bool `json:"-"`
	// Writes is that people should be able to write to the owner there, which
	// the owner was asked. A site of finished pages has no form otherwise.
	Writes bool `json:"-"`
}

// Package is what the package of a site of that name is called: the one it
// takes the place of, or the name's own.
func (b SiteBrief) Package(site string) string {
	if b.InPlaceOf != "" {
		return b.InPlaceOf
	}
	return PackageName(site)
}

// MaxBrief bounds a brief, in letters: a paragraph, not a document.
const MaxBrief = 2000

// Bounds on what a built site holds, so a person can read all of it.
const (
	maxSitePages = 16
	maxSiteForms = 4
)

// SiteKind is a kind of site the builder knows how to start.
type SiteKind struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	// Colour and Style are the look it starts with.
	Colour string `json:"colour"`
	Style  string `json:"style"`
	// Picture is the one its first page opens with, until there is a better.
	Picture string `json:"picture,omitempty"`
	// Names are what people call theirs, each of them one that it is found by.
	Names []string `json:"names,omitempty"`
	// words in a description name this kind. signs are what one sells, does or
	// has, which speak for it and name nothing, and hints only lean to it
	// (nearkinds.go).
	words, signs, hints string
	// pages are its pages before the ones every site has, with the services
	// the description names (asked.go).
	pages func(name string, services []string) []sitePage
	// sells is whether it has a shop in it, and byPiece whether one person's
	// has what stands on its menu as things for sale (shop.go).
	sells, byPiece bool
	// data is what the people who sign in keep in it, for an app. An app has
	// its own pages and the privacy page, and nothing a visitor to a website
	// would look for: no contact page, no question box.
	data func() []AppDraft
}

// sitePage is a page and where it sits in the main menu: a label of ""
// leaves it out.
type sitePage struct {
	name, label string
	body        obj
}

type obj = map[string]any

// SiteKinds lists the kinds of site, in the order a screen offers them.
func SiteKinds() []SiteKind { return siteKinds }

// SiteKindNamed returns a kind by name.
func SiteKindNamed(name string) (SiteKind, bool) {
	for _, k := range siteKinds {
		if k.Name == name {
			return k, true
		}
	}
	return SiteKind{}, false
}

// mark is a blank for the person to fill in.
var mark = section.Mark

func sec(kind string, fields obj) any { return obj{kind: fields} }

func hero(lead, cta, ctaHref, second, secondHref string) obj {
	h := obj{"style": "center", "surface": "surface-wash", "lead": lead}
	if cta != "" {
		h["cta_label"], h["cta_href"] = cta, ctaHref
	}
	if second != "" {
		h["secondary_label"], h["secondary_href"] = second, secondHref
	}
	return h
}

func plainHero(lead string) obj { return obj{"style": "plain", "lead": lead} }

func card(icon, title, body string) obj { return obj{"icon": icon, "title": title, "body": body} }

func step(title, body string) obj { return obj{"title": title, "body": body} }

func qa(q, a string) obj { return obj{"q": q, "a": a} }

func cta(title, body, label, href string) any {
	return sec("cta", obj{"title": title, "body": body, "cta_label": label, "cta_href": href})
}

func row(cells ...any) obj { return obj{"cells": cells} }

var siteKinds = []SiteKind{
	{
		Name: "business", Title: "A business",
		Summary: "What you offer, how working with you goes, and how to get in touch.",
		Colour:  "#1f5c4a", Style: "studio", Picture: "/art/arches.jpg",
		Names: []string{"Hairdresser", "Plumber", "Garage", "Dog walker", "Lessons", "Guest house"},
		words: "service services consultant consulting consultancy agency plumber plumbing electrician electrics lawyer solicitor law " +
			"legal accountant accounting bookkeeping bookkeeper tax taxes clinic doctor nurse dentist dental therapist therapy " +
			"massage masseur salon barber barbershop hairdresser hairdressing hairsalon haircut hairstylist beautician beauty nails " +
			"nailstudio nailsalon makeup spa tattoo garage mechanic repair repairs cleaning cleaner builder building firm company " +
			"practice tutor tutoring teacher teaching coach coaching trainer landscaping gardener gardening lawn hedge vet " +
			"veterinary physio physiotherapy osteopath chiropractor midwife carer decorator housepainter roofer roofing plasterer tiler joiner " +
			"carpenter carpentry locksmith handyman removals storage courier taxi driver drivingschool driving dogwalker " +
			"dogwalking dogsitter petsitter petsitting groomer grooming kennels cattery stables babysitter babysitting childminder " +
			"childminding nanny optician tailor seamstress alterations dressmaker cobbler upholsterer laundry ironing launderette " +
			"hotel hostel guesthouse homestay bedandbreakfast bnb cottage campsite camping holidayflat holidayhome holidaylet " +
			"airbnb landlord yoga pilates gym fitness danceschool translator translation interpreter computerhelp computerrepair " +
			"itsupport guide trek trekking tours travelagency estateagent insurance printshop copyshop printing photocopy farm " +
			"farmer windowcleaner windowcleaning chimneysweep welder blacksmith fortune astrologer priest undertaker security " +
			"danceclass dancelesson ridinglesson lesson sharpening keycutting solarpanel counselling counselor counsellor " +
			"psychologist mediation drycleaner drycleaning tyre watchmaker valeting carwash chauffeur airporttransfer minibus " +
			"coachhire boathire marina horseriding ridingschool surfschool skischool diving climbing sauna wellness nursinghome " +
			"carehome homecare timber scrap recycling cardealer carsales pawnshop scaffolding glazier glazing blinds curtain carpet flooring fitter " +
			"bathroom heating boiler drains pestcontrol treesurgeon fencing paving mason stonemason engraving signwriter upholstery " +
			"saddler antiques auction pawnbroker marketing advertising recruitment weddingplanner eventplanner partyplanner haulage " +
			"freight movingcompany languageschool musicschool drivinginstructor instructor bank mortgage acupuncture reiki " +
			"hypnotherapy nutritionist dietician podiatrist chiropodist footcare speechtherapy hearing paragliding rafting " +
			"hairextensions barbers nailtechnician coworking photobooth bouncycastle midwives install nailbar travelagent factory " +
			"brick decorating interiordecorator pony dresses teach teaches nursery funeraldirector tailoring scaffolder " +
			"acupuncturist eyebrow eyebrows lashes eyelashes waxing manicure pedicure facials reflexology drainage driveways " +
			"bricklayer towing scrapyard skiphire notary adviser advisor pianotuner beekeeper farrier shoemaker tuition academy " +
			"personaltrainer psychotherapist optometrist guesthouse photocopying tarot palmreading clairvoyant homehelp " +
			"makewebsites buildwebsites surgery hospital rickshaw typist pictureframing framer clockmaker workshop " +
			"parlour parlor cabin lodge resort chalet villa apartment refrigeration airconditioning acrepair homeservice welding " +
			"acupressure cupping ayurveda ayurvedic studyabroad consultancies retreatcenter yogaretreat dancelessons languageclass computerclass " +
			"hennaartist mehndiartist mehendiartist nailartist tattooartist " +
			"musicclass artclass cookingclass dogtrainer photolab carrental bikerental scooterrental tourguide daytrips daytours citytour citytours treks",
		signs: "appointment booking advance quote estimate install installation service servicing hour callout emergency client clients commercial " +
			"domestic nights checkin deck decks porch porches shed sheds patio patios roof roofs gutter gutters kitchens tiles wiring lawnmower mower " +
			"mowers chainsaw engine boiler pipe pipes drill drilling borewell tank tanks tutor exam exams visa paperwork batch " +
			"admission admissions training certificate hour bride brides bridal threading henna brow lash pressons therapy treatment treatments scooter scooters " +
			"motorbike motorbikes tourists travelers travellers trip tandem scenic pickup delivery deliver delivers delivering electric",
		hints: "kiosk fence fences riding van trade job hire hiring rent renting rental room rooms " +
			"breakfast car bike bicycle mend fix hair cut nail teach learn piano guitar violin singing swimming maths english " +
			"language child children baby walk dog pet animal house home wash clean mow cake bake baker baking egg vegetable milk " +
			"cheese clothes shoe phone computer tv help paint book appointment visit area local town band dj play wedding party " +
			"office market stall sewing sharpen knife knives key tool solar watch wool horse boat bus truck airport window door " +
			"wood goat sheep cattle fruit apple potato plant used phones care marriage toy skating surf ski karate judo drive " +
			"drives table electric poodle gift housekeeping lessons money dance swim dress agent interior fitting",
		pages: func(name string, named []string) []sitePage {
			services := serviceCards(named)
			return []sitePage{
				{name: "index", body: obj{
					"title": name,
					"hero":  hero(mark("a sentence on what you do and who it is for"), "Get in touch", "/contact", "What we do", "/services"),
					"sections": []any{
						sec("features", obj{"title": "What we do", "columns": "3", "items": services}),
						sec("steps", obj{"title": "How it works", "items": []any{
							step("Tell us what you need", "Send a message, or ask a question in the box below."),
							step("We talk it through", mark("what happens after somebody gets in touch")),
							step("We get to work", mark("how the work is done, and how long it usually takes")),
						}}),
						sec("faq", obj{"title": "Questions", "items": []any{
							qa("Where do you work?", mark("the area you cover")),
							qa("What does it cost?", mark("how you price your work")),
							qa("How soon can you start?", mark("how far ahead you are booked")),
						}}),
						cta("Tell us what you need", "Send a message and we will get back to you.", "Get in touch", "/contact"),
					},
				}},
				{name: "services", label: "What we do", body: obj{
					"title": "What we do",
					"hero":  plainHero(mark("a sentence on the work you take on")),
					"sections": []any{
						sec("features", obj{"title": "Services", "columns": "3", "items": services}),
						cta("Not sure which you need?", "Tell us about the job and we will say.", "Get in touch", "/contact"),
					},
				}},
			}
		},
	},
	{
		Name: "shop", Title: "A shop",
		Summary: "What you sell, each with its picture, its price and a page of its own.",
		Colour:  "#7c3aed", Style: "studio", Picture: "/art/blocks.jpg",
		Names: []string{"Flower shop", "Clothes", "Gifts", "Second-hand", "Handmade things", "Farm shop"},
		words: "florist flowershop flower bouquet shoeshop bookshop clothesshop farmshop giftshop toyshop petshop " +
			"hardwareshop charityshop secondhand vintage boutique pharmacy chemist butcher fishmonger greengrocer " +
			"grocer grocery supermarket cosmetics soap candle stationery newsagent hardware gardencentre " +
			"plantnursery honey pashmina sari ironmonger dealer merchant wholesaler importer exporter vegbox " +
			"dollsclothes firewood furniture carpet vegetable vegetables milk cheese " +
			"shop store shops kiosk webshop onlineshop onlinestore eshop ecommerce goods products merchandise resale thrift",
		signs: "sell selling sells sold seller buy buys buyer order orders ordered ordering preorder ship ships shipping shipped postage pickup delivery homedelivery deliver delivers wholesale retail " +
			"resell reseller flavor flavors flavour flavours dozen pieces piece stock instock sizes size pricelist madetoorder forsale " +
			"shirt shirts tshirt tee tees hoodie hoodies sweater jumper jacket coat kurta kurtas saree dhaka topi waistcoat waistcoats shawl " +
			"scarf scarves hat cap sock gloves shoe shoes sneaker sneakers boot boots slipper slippers sandal sandals uniform fabric cloth cloths clothing " +
			"bag handbag backpack purse wallet belt watch watches earring ring rings necklace bracelet bangle bead beads pendant " +
			"mug cup plate bowl bowls spoon spoons knife knives vase coaster coasters tray trays basket cushion blanket rug lampshade " +
			"toy doll plushie plushies puppet sticker stickers poster card cards notebook notebooks incense perfume lotion balm shampoo oils " +
			"tea spice spices herbs pickle achar ghee oil egg eggs syrup seed seeds seedling seedlings plant plants sapling goat goats " +
			"fan light wire battery charger spareparts parts accessories phonecase phonestand template templates preset presets stencil " +
			"bean beans nuts rice flour dryfruit thangka singingbowl felt wool hanger hangers bikes boxes",
		hints: "sale price prices things customer stall market stand farm clothes dresses store shopping",
		pages: shopPages, sells: true,
	},
	{
		Name: "product", Title: "A product or app",
		Summary: "What it does, how it works, what it costs and how to start.",
		Colour:  "#3355ff", Style: "signal", Picture: "/art/layers.jpg",
		Names: []string{"Game", "Phone app", "Invention", "Gadget"},
		words: "software saas platform product startup api tool plugin extension device gadget subscription dashboard automation " +
			"integration game computergame videogame boardgame cardgame puzzle invention invented invent inventor phoneapp " +
			"mobileapp program programme robot prototype timer reminder calculator drone sensor patent chatbot quizapp gameapp " +
			"mousetrap " +
			"mod spreadsheet smartwatch opensource planner scanner simulator converter generator electronics jigsaw tracker phonestand",
		signs: "download downloads downloadable template templates preset presets digital pdf printed designed renames tracks",
		hints: "app apps learn count sort phone computer machine new kind code works clock alarm lamp trap quiz kit engine remember " +
			"built mobile",
		pages: func(name string, _ []string) []sitePage {
			return []sitePage{
				{name: "index", body: obj{
					"title": name,
					"hero":  hero(mark("a sentence on what it does and who it is for"), "Try it", "/contact", "How it works", "/how-it-works"),
					"sections": []any{
						sec("features", obj{"title": "What it does", "columns": "3", "items": []any{
							card("bolt", mark("the first thing it does"), mark("why the first thing matters to somebody using it")),
							card("shield", mark("the second thing it does"), mark("why the second thing matters")),
							card("insights", mark("the third thing it does"), mark("why the third thing matters")),
						}}),
						sec("faq", obj{"title": "Questions", "items": []any{
							qa("Who is it for?", mark("who it is for")),
							qa("What does it cost?", mark("what it costs, or that it is free")),
							qa("Where is my data kept?", mark("where data is kept and who can see it")),
						}}),
						cta("See it at work", mark("the one thing to do to start"), "Try it", "/contact"),
					},
				}},
				{name: "how-it-works", label: "How it works", body: obj{
					"title": "How it works",
					"hero":  plainHero(mark("a sentence on how it works")),
					"sections": []any{
						sec("steps", obj{"title": "From start to done", "items": []any{
							step(mark("the first step"), mark("what somebody does first")),
							step(mark("the second step"), mark("what happens next")),
							step(mark("the third step"), mark("what they have at the end")),
						}}),
					},
				}},
				{name: "pricing", label: "Pricing", body: obj{
					"title": "Pricing",
					"hero":  plainHero(mark("a sentence on how pricing works")),
					"sections": []any{
						sec("pricing", obj{"title": "Plans", "items": []any{
							obj{"name": mark("your first plan"), "price": mark("the first plan's price"), "period": "/month",
								"body": mark("who the first plan is for"), "cta_label": "Start", "cta_href": "/contact"},
							obj{"name": mark("your second plan"), "price": mark("the second plan's price"), "period": "/month",
								"featured": "featured", "body": mark("who the second plan is for"),
								"cta_label": "Start", "cta_href": "/contact"},
						}}),
					},
				}},
			}
		},
	},
	{
		Name: "restaurant", Title: "A café, restaurant or bar", byPiece: true,
		Summary: "The food, when you are open, where to find you and how to get in touch.",
		Colour:  "#9a3412", Style: "atelier", Picture: "/art/table.jpg",
		Names: []string{"Bakery", "Café", "Pub", "Food van", "Pizzeria", "Takeaway"},
		words: "restaurant cafe café coffee coffeeshop bakery bakehouse baker bar pub inn bistro kitchen pizzeria pizza pizzaplace " +
			"deli diner brewery takeaway catering caterer tearoom teahouse teashop food foodvan foodtruck foodstall streetfood " +
			"brunch lunch dinner breakfastbar patisserie confectioner wine winebar icecream icecreamshop gelato dessert sandwich " +
			"sandwichshop burger kebab sushi noodle momo curry tapas pancake waffle crepe chips fishandchips chippy beer beergarden " +
			"cocktail juice smoothie canteen buffet menu dish cook chef soup pie pastry bread loaf snack snackbar steak grill " +
			"barbecue bbq meal hotdog donut doughnut roastery cupcake cheesecake chocolatier chocolates vegetarian vegan " +
			"pancakehouse cookery dumpling dumplings salad wrap roast pickles " +
			"creperie cafeteria samosa tuckshop biryani tandoori ramen bagel muffin scone gingerbread toffee fudge candy " +
			"sweetshop roti taco burrito falafel seafood tavern taverna trattoria gastropub distillery vineyard winery cider " +
			"cakeshop cakemaker chipshop friedchicken grilled marmalade chutney thukpa breakfastplace " +
			"tiffin lunchbox mealprep mealbox khaja bhojanalaya bhoj cocktails tamale tamales empanada pierogi dosa idli thali paratha pakora " +
			"namkeen mithai laddu jalebi dahi curd yogurt lassi chowmein brisket barbecued hotsauce saladbar homecooked homecooking",
		signs: "achar pickle ketchup sauce craft takeout dinein reserve pickup delivery homedelivery",
		hints: "kiosk chicken rice lemonade cinnamon rolls breakfast place cake bake baking biscuit cookie chocolate tea eat drink table sweet jam birthday hot recipe meat fish",
		pages: func(name string, _ []string) []sitePage {
			return []sitePage{
				{name: "index", body: obj{
					"title": name,
					"hero":  hero(mark("a sentence on the food and the place"), "See the menu", "/menu", "Find us", "/visit"),
					"sections": []any{
						sec("features", obj{"title": onTheMenu, "columns": "3", "items": []any{
							card("restaurant", mark("your best-known dish"), mark("what is in your best-known dish")),
							card("local_cafe", mark("a second dish or drink"), mark("what is in the second dish or drink")),
							card("star", mark("a third dish"), mark("what is in the third dish")),
						}}),
						sec("split", obj{"title": "Come and see us", "image": "", "alt": "", "paragraphs": []any{
							mark("your address"), mark("your opening hours, in a sentence"),
						}}),
						cta("Hungry?", "Come and eat with us.", "Find us", "/visit"),
					},
				}},
				{name: "menu", label: "Menu", body: obj{
					"title": "Menu",
					"hero":  plainHero(mark("when this menu is served")),
					"sections": []any{
						sec("table", obj{"title": "Food", "caption": "Dishes and prices",
							"columns": []any{"Dish", "Price"}, "rows": []any{
								row(mark("your best-known dish"), mark("the price of your best-known dish")),
								row(mark("a second dish or drink"), mark("the price of the second dish or drink")),
								row(mark("a third dish"), mark("the price of the third dish")),
							}}),
						sec("prose", obj{"title": "Allergies", "paragraphs": []any{mark("how somebody finds out what is in each dish")}}),
					},
				}},
				{name: "visit", label: "Visit", body: obj{
					"title": "Visit",
					"hero":  plainHero(mark("your address")),
					"sections": []any{
						sec("table", obj{"title": "Opening hours", "caption": "When we are open",
							"columns": []any{"Day", "Hours"}, "rows": []any{
								row("Monday to Friday", mark("weekday hours")),
								row("Saturday", mark("Saturday hours")),
								row("Sunday", mark("Sunday hours")),
							}}),
						sec("prose", obj{"title": "Getting here", "paragraphs": []any{
							mark("how to get there, and where to park"),
							mark("step-free access and anything else a visitor should know"),
						}}),
					},
				}},
			}
		},
	},
	{
		Name: "portfolio", Title: "Your own work",
		Summary: "Paintings, photographs, poems or music: your work first, then who made it.",
		Colour:  "#0f3d3e", Style: "atelier", Picture: "/art/ribbon.jpg",
		Names: []string{"Painter", "Photographer", "Potter", "Writer", "Musician"},
		words: "portfolio photographer photography photograph photo foto designer illustrator illustration artist artwork art arts " +
			"architect architecture maker potter pottery ceramics painter painting drawing sketch sketches cartoon comic creative " +
			"freelance freelancer filmmaker film video animator animation sculptor sculpture jeweller jewellery jewelry weaver " +
			"knitting knitwear crochet quilt embroidery handmade handicraft carving woodcarving woodwork woodturning writer writing " +
			"author poem poet poetry novel novelist shortstory musician song songwriter album singer composer blog blogger diary " +
			"journal cv curriculum resume résumé gallery tattooist tattooartist stylist actor actress model models lego collection calligraphy " +
			"sketchbook watercolour watercolor tapestry band dancer magician clown juggler comedian podcast vlog youtube essay " +
			"memoir memories biography costume cosplay origami bonsai minecraft stainedglass crocheted patterns pattern " +
			"interiordesigner fashiondesigner webdesigner portrait graffiti " +
			"knitted lyrics playwright journalist violinist pianist guitarist drummer rapper linocut printmaker engraver " +
			"dollsclothes goldsmith silversmith glassblower basketry leatherwork macrame sewn quilting comedy scrapbook photoalbum portraits doodles",
		signs: "videography videographer cinematography vlogs write writes wrote sketches draws carve carved sew sewn knit crocheted handcrafted turned forged " +
			"clay resin macrame earring necklace bracelet ring rings thangka patterns logo commission commissions gigs shows",
		hints: "homework picture pot pots knit sew sewed story stories book music show draw paint made make craft wood glass travel travels " +
			"journey work school garden cat hobby wooden toy violin guitar piano play dance recipe stamp coin doll train bird built " +
			"project colour grandchildren grandmother carve animal pictures letter life hiking thesis writes sing singing design " +
			"application oil interior",
		pages: func(name string, _ []string) []sitePage {
			work := []any{
				obj{"image": "", "alt": "", "caption": mark("a piece of work")},
				obj{"image": "", "alt": "", "caption": mark("another piece")},
				obj{"image": "", "alt": "", "caption": mark("a third piece")},
			}
			return []sitePage{
				{name: "index", body: obj{
					"title": name,
					"hero":  hero(mark("a sentence on the work you make"), "See the work", "/work", "Get in touch", "/contact"),
					"sections": []any{
						sec("gallery", obj{"title": "Selected work", "shape": "square", "items": work}),
						cta("Have something in mind?", "Tell me about it.", "Get in touch", "/contact"),
					},
				}},
				{name: "work", label: "Work", body: obj{
					"title": "Work",
					"hero":  plainHero(mark("a sentence on the kind of work you take on")),
					"sections": []any{
						sec("gallery", obj{"title": "Projects", "shape": "square", "items": work}),
						sec("steps", obj{"title": "Working together", "items": []any{
							step("Get in touch", "Say what you have in mind, and when you need it."),
							step(mark("what happens next"), mark("how you agree the brief and the price")),
							step(mark("how it ends"), mark("what somebody receives at the end")),
						}}),
					},
				}},
			}
		},
	},
	{
		Name: "community", Title: "A club, charity or group",
		Summary: "What you do, how to join in and how to help.",
		Colour:  "#2f6b2f", Style: "studio", Picture: "/art/spheres.jpg",
		Names: []string{"Choir", "Football club", "Church", "School class", "Village"},
		words: "charity nonprofit non-profit volunteer volunteering club community association society foundation church chapel mosque " +
			"temple synagogue monastery gompa schoolclass kindergarten nursery nurseryschool playgroup parish congregation group " +
			"trust cooperative co-op union scout guides choir orchestra brassband team footballclub league allotment resident " +
			"tenant tenants neighbour neighbor neighbourhood neighborhood hamlet parents pta youth youthclub pensioners senior " +
			"citizens selfhelp firebrigade animalrescue rescue shelter foodbank refugees knittingcircle circle bookclub chessclub " +
			"chess ngo campaign petition council library museum federation rotary ringers bellringers brownies cubs prayer bible " +
			"sangha gurdwara shrine ashram mission ministry homeless amateur footballteam footballers ourschool villagehall " +
			"schoolclub university students alumni friendsof fc quiltingbee sewingbee committee supportgroup helpers carers residents orphanage orphans " +
			"buddhist hindu muslim christian jewish sikh samiti " +
			"ramblers rambling masjid mandir pagoda cadets guild legion veterans fanclub supporters samaj guthi sisterhood " +
			"twinning",
		signs: "notices savings members dads mums moms fathers mothers",
		hints: "centre center saving save friends hedgehog we our us together meet join member help mother father family people town street history old donate sport sports dog " +
			"animal school class classroom football rugby cricket netball hockey basketball tennis golf running cycling sailing " +
			"rowing bowling judo karate theatre village homes woman women men bridge",
		pages: func(name string, _ []string) []sitePage {
			return []sitePage{
				{name: "index", body: obj{
					"title": name,
					"hero":  hero(mark("a sentence on what you do and for whom"), "Get involved", "/get-involved", "About us", "/about"),
					"sections": []any{
						sec("features", obj{"title": "What we do", "columns": "3", "items": []any{
							card("groups", mark("something you do"), mark("who that helps, and how")),
							card("favorite", mark("something else you do"), mark("who the second thing helps, and how")),
							card("calendar_month", mark("a third thing you do"), mark("who the third thing helps, and how")),
						}}),
						sec("steps", obj{"title": "How to join in", "items": []any{
							step("Say hello", "Tell us you are interested on the get involved page."),
							step(mark("what happens next"), mark("how a new person is welcomed")),
							step("Come along", mark("where and when you meet")),
						}}),
						cta("Every bit helps", "There is a way to help whatever time you have.", "Get involved", "/get-involved"),
					},
				}},
				{name: "get-involved", label: "Get involved", body: obj{
					"title": "Get involved",
					"hero":  plainHero("Tell us you would like to help, and we will be in touch."),
					"form":  "volunteer",
					"sections": []any{
						sec("features", obj{"title": "Ways to help", "columns": "3", "items": []any{
							card("favorite", "Volunteer", mark("what volunteers do, and how much time it takes")),
							card("groups", "Join", mark("how to become a member, and what it costs")),
							card("campaign", "Spread the word", "Tell somebody who would want to know about us."),
						}}),
					},
				}},
			}
		},
	},
	{
		Name: "event", Title: "An event",
		Summary: "When and where, what happens, and how to come.",
		Colour:  "#c2185b", Style: "poster", Picture: "/art/stage.jpg",
		Names: []string{"Wedding", "Birthday party", "Festival", "Concert", "School fair"},
		words: "conference festival wedding event meetup summit workshop gig concert exhibition fair fayre fete schoolfair funfair " +
			"funrun marathon party birthday birthdayparty celebration retreat hackathon launch reunion ceremony anniversary " +
			"christening baptism engagement babyshower graduation funeral memorial invitation invite christmasmarket fleamarket " +
			"quiznight openday openevening tournament carnival parade theatreplay premiere screening fundraiser charityrun " +
			"garagesale yardsale jumblesale bazaar hen stag night evening openhouse bootsale carbootsale housewarming disco ball prom pantomime recital " +
			"competition contest championship rally procession mela jatra puja tihar holi eid barmitzvah communion seminar webinar " +
			"lecture summercamp egghunt treasurehunt sponsoredwalk sponsoredrun sportsday racenight farewell " +
			"picnic bikeride bonfire fireworks gala sleepover bachelorette wake vigil expo ceilidh karaoke mehndi sangeet " +
			"bratabandha pasni teej losar reception married marrying bday gettogether leavingdo annualdinner " +
			"christmasdinner dinnerdance dinnerparty",
		hints: "100 ride turning turns run guest june july august market sunday saturday programme ticket date opening play theatre christmas easter dashain " +
			"diwali show class quiz race day walk sponsored sale camp dinner dance performance reading talk warming hunt cup carol " +
			"weekend open 18th 21st 30th 40th 50th 60th 70th 75th 80th 90th 100th",
		pages: func(name string, _ []string) []sitePage {
			return []sitePage{
				{name: "index", body: obj{
					"title": name,
					"hero": func() obj {
						h := hero(mark("a sentence on what the event is and who it is for"), "Register", "/register", "Programme", "/programme")
						h["eyebrow"] = mark("the date and the place, in a few words")
						return h
					}(),
					"sections": []any{
						sec("features", obj{"title": "What to expect", "columns": "3", "items": []any{
							card("calendar_month", mark("the main thing that happens"), mark("why somebody would come for the main thing")),
							card("groups", mark("something else that happens"), mark("why somebody would come for that")),
							card("celebration", mark("a third thing that happens"), mark("why somebody would come for the third")),
						}}),
						sec("faq", obj{"title": "Questions", "items": []any{
							qa("Where is it?", mark("the venue and how to get there")),
							qa("What does it cost?", mark("what it costs, or that it is free")),
							qa("Is it accessible?", mark("step-free access, seating and anything else people ask")),
						}}),
						cta("Coming?", "Registering takes a minute.", "Register", "/register"),
					},
				}},
				{name: "programme", label: "Programme", body: obj{
					"title": "Programme",
					"hero":  plainHero(mark("the date and the place, in a few words")),
					"sections": []any{
						sec("table", obj{"title": "The day", "caption": "Times and what happens",
							"columns": []any{"Time", "What"}, "rows": []any{
								row(mark("when it starts"), mark("what happens first")),
								row(mark("a later time"), mark("what happens after that")),
							}}),
					},
				}},
				{name: "register", label: "Register", body: obj{
					"title": "Register",
					"hero":  plainHero("Tell us you are coming."),
					"form":  "register",
				}},
			}
		},
	},
	{
		// Not a website like the others: something people work in.
		Name: "app", Title: "An app people sign in to",
		Summary: "A board they share: they add to it, take things on and mark them done.",
		Colour:  "#0f766e", Style: "studio",
		words: "sign-in signin login log-in account member task todo to-do chore rota tracker kanban board teammate colleague intranet",
		hints: "team staff shared together assign add keep done internal track tracking",
		pages: func(name string, _ []string) []sitePage {
			return []sitePage{{name: "index", body: obj{
				"title":        name,
				"members_only": true,
				"hero":         plainHero("What needs doing, who has it, and what is done."),
				"sections": []any{sec("app_data", obj{"title": "Tasks", "name": "tasks", "view": "board", "group": "status",
					"button": "Add a task", "empty": "Nothing to do yet."})},
			}}}
		},
		data: func() []AppDraft {
			return []AppDraft{{
				Name: "tasks", Title: "Tasks", SeenBy: "members", Named: true,
				MembersChange: []string{"status", "who"},
				Notice:        "Everybody who is let in to this app sees what you add, with your name.",
				Purpose:       "to share the work out", Basis: "legitimate-interests",
				Fields: []form.Field{
					{Name: "what", Label: "What needs doing", Kind: form.Line, Required: true},
					{Name: "status", Label: "Status", Kind: form.Choice, Choices: []string{"To do", "Doing", "Done"}},
					{Name: "who", Label: "Who has it", Kind: form.Line},
					{Name: "due", Label: "Due", Kind: form.Date},
					{Name: "details", Label: "Details", Kind: form.Para},
				},
			}}
		},
	},
}

// siteForms are the forms a kind of site has besides the contact form.
func siteForms(kind string) []form.Form {
	switch kind {
	case "community":
		return []form.Form{{
			Name: "volunteer", Label: "Get involved",
			Fields: []form.Field{
				{Name: "name", Label: "Your name", Kind: form.Line, Required: true},
				{Name: "email", Label: "Your email address", Kind: form.Email, Required: true},
				{Name: "how", Label: "How would you like to help?", Kind: form.Para},
			},
			Notice:  "We use what you send only to get in touch about helping.",
			Purpose: "to get in touch with you about helping", Basis: "legitimate-interests", RetentionDays: 365,
		}}
	case "event":
		return []form.Form{{
			Name: "register", Label: "Register",
			Fields: []form.Field{
				{Name: "name", Label: "Your name", Kind: form.Line, Required: true},
				{Name: "email", Label: "Your email address", Kind: form.Email, Required: true},
				{Name: "notes", Label: "Anything we should know?", Kind: form.Para,
					Help: "Leave out anything you would rather not tell us."},
			},
			Notice:  "We use what you send only to organise the event and tell you about it.",
			Purpose: "to organise the event and keep you informed about it", Basis: "contract", RetentionDays: 180,
		}}
	}
	return nil
}

// contactForm is the form every built site has.
func contactForm() form.Form {
	return form.Form{
		Name: "contact", Label: "Send a message",
		Fields: []form.Field{
			{Name: "name", Label: "Your name", Kind: form.Line, Required: true},
			{Name: "email", Label: "Your email address", Kind: form.Email, Required: true, Help: "So we can reply."},
			{Name: "message", Label: "Your message", Kind: form.Para, Required: true},
		},
		Notice:  "We use what you send only to reply to you.",
		Purpose: "to reply to your message", Basis: "legitimate-interests", RetentionDays: 365,
	}
}

// helpBot is the question box every built site has. It answers from the
// published pages only, without a model, so nothing a visitor asks leaves
// the site; the privacy page says so, and an owner who turns a model on
// later decides what to tell visitors about it.
func helpBot(name string, suggestions []string) assistant.Assistant {
	if len(suggestions) > assistant.MaxSuggestions {
		suggestions = suggestions[:assistant.MaxSuggestions]
	}
	return assistant.Assistant{
		Name: "help", Title: "Ask " + name,
		Greeting: "Ask a question. The answer comes from this site's own pages.",
		Refusal:  "This site does not say. The contact page is the way to ask a person.",
		Public:   true,
		Actions: []assistant.Action{{Name: "contact", Kind: assistant.Form, Target: "contact",
			Description: "Send a message to the people who run this site", Fields: []string{"message"}}},
		Launcher: &assistant.Launcher{Style: "pill", Label: "Ask", Suggestions: suggestions},
	}
}

// QuestionBox is the question box a built or imported site has: answering
// from the site's own pages, sending nothing anywhere, offering the contact
// form when there is one.
func QuestionBox(siteName string, suggestions []string, contact bool) assistant.Assistant {
	a := helpBot(siteName, suggestions)
	if !contact {
		a.Actions = nil
		a.Refusal = "This site does not say."
	}
	return a
}

// BuildSite writes a site package from a brief, without a model.
func BuildSite(b SiteBrief, by string, now time.Time) (*Package, error) {
	b.Description = strings.TrimSpace(b.Description)
	b.Name = strings.TrimSpace(b.Name)
	if utf8.RuneCountInString(b.Description) > MaxBrief {
		return nil, fmt.Errorf("a description is at most %d characters", MaxBrief)
	}
	if b.Name == "" {
		return nil, fmt.Errorf("give the site a name: without a model, nothing can suggest one")
	}
	kind, ok := SiteKindNamed(b.Kind)
	if b.Kind == "" {
		kind, ok = GuessSiteKind(b.Description), true
	}
	if !ok {
		return nil, fmt.Errorf("there is no kind of site called %q; one of %s", b.Kind, strings.Join(siteKindNames(), ", "))
	}
	s := &Site{Name: b.Name, Starter: "sections", Style: kind.Style, Colour: kind.Colour}
	if b.Style != "" {
		s.Style = b.Style
	}
	if b.Colour != "" {
		s.Colour = b.Colour
	}
	if b.Scheme != "" {
		if !slices.Contains(theme.SchemeChoices, b.Scheme) {
			return nil, fmt.Errorf("there is no scheme called %q; one of %s", b.Scheme, strings.Join(theme.SchemeChoices, ", "))
		}
		s.Scheme = b.Scheme
	}
	p := &Package{
		Format: Format, Name: b.Package(b.Name), Version: "1.0.0", Title: clip(b.Name, 120),
		Purpose: clip("The whole website of "+b.Name+": its pages, menus, forms, question box and look.", 600),
		Made:    &Made{By: by, From: clip(b.Description, 600), At: now.UTC()},
		Site:    s,
	}
	main := menu.Menu{Name: "main", Label: "Main"}
	order := 0
	add := func(sp sitePage) {
		p.Pages = append(p.Pages, Page{Name: sp.name, Body: sp.body})
		if sp.label != "" {
			order += 10
			main.Items = append(main.Items, menu.Item{ID: sp.name, Label: sp.label, Kind: menu.Page, Target: sp.name, Order: order})
		}
	}
	for _, sp := range kind.pages(b.Name, ServicesNamed(b.Description)) {
		add(sp)
	}
	if kind.Picture != "" {
		setPicture(p, kind.Picture)
	}
	if kind.data != nil {
		for _, err := range compileAppData(p, kind.data(), "", Around{}) {
			return nil, err
		}
		p.Menus = []menu.Menu{main}
		finishSite(p, SiteBrief{})
		return p, nil
	}
	if !hasPage(p, "about") {
		add(sitePage{name: "about", label: "About", body: obj{
			"title": "About",
			"hero":  plainHero(mark("who you are, in a sentence")),
			"sections": []any{
				sec("prose", obj{"title": "Our story", "paragraphs": []any{
					mark("how it started"), mark("what you care about, and why"),
				}}),
			},
		}})
	}
	add(sitePage{name: "contact", label: "Contact", body: obj{
		"title": "Contact",
		"hero":  plainHero("Send a message, or ask a question and get an answer straight away."),
		"form":  "contact",
		"sections": []any{
			// Nothing is drawn for it until the business has said where it is
			// (internal/business), and then it is here with no edit to make.
			sec("business", obj{"title": "Find us"}),
			sec("ask", obj{"title": "Ask a question", "assistant": "help", "label": "Your question", "button": "Ask"}),
		},
	}})
	p.Menus = []menu.Menu{main}
	p.Forms = append([]form.Form{contactForm()}, siteForms(kind.Name)...)
	p.Chatbots = []assistant.Assistant{helpBot(b.Name, faqQuestions(p))}
	if kind.sells {
		Sells(p)
	}
	if b.PagesOnly {
		if kind.byPiece {
			soldByPiece(p)
		}
		pagesOnly(p, b.Writes)
	}
	finishSite(p, b)
	return p, nil
}

func siteKindNames() []string {
	var out []string
	for _, k := range siteKinds {
		out = append(out, k.Name)
	}
	return out
}

func hasPage(p *Package, name string) bool {
	for _, pg := range p.Pages {
		if pg.Name == name {
			return true
		}
	}
	return false
}

// PackageName is a package name from a site's name: harts-bakery from
// Hart's Bakery, or site when nothing usable is left.
func PackageName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r == '\'' || r == '’':
			continue
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 58 {
		out = strings.Trim(out[:58], "-")
	}
	if out == "" || !unicode.IsLetter(rune(out[0])) {
		out = "site-" + out
	}
	out = strings.Trim(out, "-")
	if !reName.MatchString(out) {
		return "site"
	}
	return out
}

// faqQuestions are the questions a site's pages already answer, for the
// question box to offer before anybody asks.
func faqQuestions(p *Package) []string {
	var out []string
	for _, pg := range p.Pages {
		secs, _ := pg.Body["sections"].([]any)
		for _, s := range secs {
			m, _ := s.(map[string]any)
			f, _ := m["faq"].(map[string]any)
			items, _ := f["items"].([]any)
			for _, it := range items {
				q, _ := it.(map[string]any)["q"].(string)
				if q = strings.TrimSpace(q); q != "" && len(section.Unfilled(q)) == 0 &&
					len([]rune(q)) <= assistant.MaxSuggestionLen && len(out) < assistant.MaxSuggestions {
					out = append(out, q)
				}
			}
		}
	}
	return out
}

// finishSite writes what a built site always has and nobody drafts: the
// privacy page, from what the package collects, and the footer menu.
func finishSite(p *Package, b SiteBrief) {
	body := privacyPage(p, b)
	kept := p.Pages[:0]
	for _, pg := range p.Pages {
		if pg.Name != "privacy" {
			kept = append(kept, pg)
		}
	}
	p.Pages = append(kept, Page{Name: "privacy", Body: body})

	foot := menu.Menu{Name: "foot", Label: "Footer"}
	if hasPage(p, "contact") {
		foot.Items = append(foot.Items, menu.Item{ID: "contact", Label: "Contact", Kind: menu.Page, Target: "contact", Order: 10})
	}
	foot.Items = append(foot.Items, menu.Item{ID: "privacy", Label: "Privacy", Kind: menu.Page, Target: "privacy", Order: 20})
	menus := p.Menus[:0]
	for _, m := range p.Menus {
		if m.Name != "foot" {
			menus = append(menus, m)
		}
	}
	p.Menus = append(menus, foot)
	describePages(p)
}

// describePages gives every page that has none a description: the sentence
// its hero opens with, which is what the page is. The layouts write a
// page's description as its meta description and og:description, and no
// built page had one, so a search result and a link preview had nothing to
// say about any of them. The home page's sentence is the blank somebody
// fills in with what the site is for, so filling it in once fills both, and
// a page with that blank still in its description is not published either.
func describePages(p *Package) {
	for _, pg := range p.Pages {
		if d, _ := pg.Body["description"].(string); strings.TrimSpace(d) != "" {
			continue
		}
		hero, _ := pg.Body["hero"].(map[string]any)
		if lead, _ := hero["lead"].(string); strings.TrimSpace(lead) != "" {
			pg.Body["description"] = lead
		}
	}
}

// privacyPage says what the site collects, from the package itself: so it
// is true of the site, whoever wrote the rest.
func privacyPage(p *Package, b SiteBrief) obj {
	where := map[string]string{}
	for _, pg := range p.Pages {
		if f, _ := pg.Body["form"].(string); f != "" {
			title, _ := pg.Body["title"].(string)
			if title == "" {
				title = pg.Name
			}
			where[f] = title
		}
	}
	ask := "use the contact form"
	if !slices.ContainsFunc(p.Forms, func(f form.Form) bool { return f.Name == "contact" }) {
		ask = "write to " + mark(askEmail)
	}
	paras := []any{
		"The site is run by " + mark("the name of the person or organisation that runs this site") +
			". To ask about your data, " + ask + ".",
	}
	if b.PagesOnly {
		// Who runs it and where to write to them stand on the card, and a part
		// above this one says both from there.
		paras = nil
		if strings.HasPrefix(ask, "use") {
			paras = []any{"To ask about your data, " + ask + "."}
		}
	}
	for _, f := range p.Forms {
		// The jobs that read it, and where they go on to, as they come with
		// the site.
		for _, m := range p.Agents {
			if m.MayCall("form_answers", "form", f.Name) {
				f.ReadBy, f.SentOn = append(f.ReadBy, m.Name), append(f.SentOn, hostsOf(m)...)
			}
		}
		var asks []string
		for _, fl := range f.Fields {
			asks = append(asks, strings.ToLower(strings.TrimSuffix(strings.TrimSpace(fl.Label), "?")))
		}
		label := f.Label
		if label == "" {
			label = f.Name
		}
		on := ""
		if page, ok := where[f.Name]; ok {
			on = " on the " + page + " page"
		}
		paras = append(paras, fmt.Sprintf("The %s form%s asks for %s. %s", label, on, joinAnd(asks), f.Told()))
	}
	for i := range p.AppData {
		c := &p.AppData[i]
		var hosts []string
		for _, m := range p.Agents {
			if m.MayCall("member_records", "collection", c.Name) {
				hosts = append(hosts, hostsOf(m)...)
			}
		}
		paras = append(paras, fmt.Sprintf("%s: when you are signed in you can add %s. %s", c.Title,
			strings.ToLower(joinAnd(plain(c.Fields))), c.TellingOf(slices.Compact(hosts))))
	}
	if len(p.AppData) > 0 {
		paras = append(paras, "An account is a name and a passkey, kept until you delete it, which you can do yourself on "+
			"your account page. Being signed in uses one cookie, which is only for that.")
	}
	for _, a := range p.Chatbots {
		if a.Public {
			paras = append(paras, "The question box answers from this site's own pages. What you ask it is not "+
				"stored, and is not sent anywhere else.")
		}
	}
	about := "What this site collects about you, why, and for how long."
	if b.PagesOnly {
		if len(p.Forms) == 0 {
			about = "What happens when you read this site."
		}
		paras = append(paras, truthOnline(p, b.Writes)...)
	} else {
		paras = append(paras, privacy.Served)
	}
	paras = append(paras,
		"You can ask what we hold about you, and ask us to correct or delete it. You can also complain to "+
			mark("your data protection authority, such as the ICO in the UK")+".")
	parts := []any{sec("prose", obj{"title": "", "paragraphs": paras})}
	if b.PagesOnly {
		parts = append([]any{sec("business", obj{"title": "Who runs this site", "show": business.OnlyOwner})}, parts...)
	}
	return obj{"title": "Privacy", "hero": plainHero(about), "sections": parts}
}

// hostsOf is where an agent's tools are.
func hostsOf(m agent.Manifest) []string {
	var out []string
	for _, t := range m.Tools {
		if !slices.Contains(out, t.Host) {
			out = append(out, t.Host)
		}
	}
	return out
}

// plain is fields by their labels, as a sentence lists them.
func plain(fields []form.Field) []string {
	var out []string
	for _, f := range fields {
		l := strings.TrimRight(strings.TrimSpace(f.Label), "?:.")
		if l == "" {
			l = f.Name
		}
		out = append(out, l)
	}
	return out
}

func joinAnd(xs []string) string {
	switch len(xs) {
	case 0:
		return "nothing"
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

// SitePrompt is the system prompt for drafting a site: what a site package
// holds, the rule about facts, and every section kind with its shape.
func SitePrompt(kinds []section.Kind) string {
	var b strings.Builder
	b.WriteString(`You write websites for Quilzo, a content platform. You are given a brief and a starting site, as one JSON package. Answer with the whole package rewritten for the brief, as one JSON object and nothing else.

Rules:
- Keep these keys and add no others but sells, app_data, accounts and jobs: format, name, version, title, purpose, site, forms, pages, menus, chatbots.
- Write the words for this brief: headings, leads, cards, steps, questions and answers. Plain, warm and specific, in the language of the brief. No hype, no lorem ipsum.
- Never make up a fact. A price, an address, a phone number, an email address, opening hours, a date, a person's name, a quote, a review, a figure, a client, an award: when the brief does not give it, write [[what goes here]] instead, such as [[your opening hours]]. The owner fills these in, and the site cannot be published until they do. Use the same words for the same blank everywhere.
- site: name is what the site is called; keep it if the brief names the site. description is one sentence for search results. Its look is decided already: leave style, colour, tokens and the rest as they are.
- The home page follows the shape the design gives, when there is one. No two sections in a row are of the same kind or look alike; a grid of cards at most once on a page; every second split has flip. 4 to 7 sections. A card without a picture says something worth the space it takes.
- Every home page of a website has one large picture, in the hero: image and alt. Pictures come from this list only (` + artList() + `), each at most once on the site; alt says what it shows. A split needs one too, or is another kind of section.
- pages: [{name, body}]. Keep the page index, and contact and privacy when the starting site has them. You may add, remove and rename the others; at most ` + fmt.Sprint(maxSitePages) + ` pages. A page name is lower-case words joined by hyphens. A body has a title, a hero {eyebrow, lead, cta_label, cta_href, secondary_label, secondary_href} and sections. A section is an object with one key, its kind. A link to a page of the site is "/" and the page name, or "/" for index; link to nothing else.
- A page shows one of the site's forms with "form": "FORM". The privacy page is written for you from the forms; leave it as it is.
- forms: you may reword the contact form and add fields or forms the brief needs, at most ` + fmt.Sprint(maxSiteForms) + `. Field kinds: line, para, email, number, date, choice (with choices), agree. Each form has a notice, a purpose and a basis (consent, contract, legitimate-interests); consent needs a required agree field. Ask only for what the form is for.
- menus: main lists the pages a visitor needs, in order; foot is written for you. Every entry is {id, label, kind: "page", target: PAGE, order}.
- chatbots: when the starting site has one, called help, keep it; you may reword its title, greeting and suggestions.
- A starting site with app_data and no contact page is an app. Make what the brief describes: its app_data, and index as the app itself, showing it. Add no contact page, form, chatbot or page about it unless the brief asks.
` + ShopPrompt + `  A starting site with a page that shows a listing called ` + goods.Listing + ` is a shop: keep that page, and write what the brief says is sold as sells.
` + AppDataPrompt + `  Give a site app_data when the brief is for something people use: sign in, add to, keep track of, share. Then the page that shows it is what the site is for: put it in the menu, and link to it from the home page.
` + JobsPrompt + `  Write a job only when the brief asks for something to happen by itself. This site has no records yet.
- The opening line is 2 to 7 words that nobody else in the trade could use. One action, said as what happens ("Book a table"), the same at the end. Never: seamless, elevate, unlock, solutions, passionate, "Learn more", "Get started".
- Never add agents, webhooks, URLs to other sites, scripts, HTML, styles or secrets.

Section kinds, each with an example of its shape:
`)
	for _, k := range kinds {
		stub, err := json.Marshal(k.Stub)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s %s\n", k.Name, k.Summary, stub)
	}
	return b.String()
}

// SiteRequest is the user turn for drafting a site: the brief, what the
// person chose, and the start to rewrite.
func SiteRequest(b SiteBrief, start *Package) (string, error) {
	// What people keep in it is shown as a model writes it, not as it is
	// declared: the rules are made from that, and not by a model. Who asked
	// for it, and when, is left out: it is kept here, and is not for it.
	shown := struct {
		*Package
		Made    *Made      `json:"made,omitempty"`
		AppData []AppDraft `json:"app_data,omitempty"`
		// What a shop is made of is made here as well (shop.go).
		Types       []struct{} `json:"types,omitempty"`
		Collections []struct{} `json:"collections,omitempty"`
		Listings    []struct{} `json:"listings,omitempty"`
		Shop        string     `json:"shop,omitempty"`
		Pages       []Page     `json:"pages,omitempty"`
	}{Package: start}
	for _, pg := range start.Pages {
		if _, each := pg.Body["detail"]; !each {
			shown.Pages = append(shown.Pages, pg)
		}
	}
	for i := range start.AppData {
		shown.AppData = append(shown.AppData, asDrafted(&start.AppData[i]))
	}
	body, err := json.MarshalIndent(shown, "", " ")
	if err != nil {
		return "", err
	}
	var r strings.Builder
	r.WriteString("Brief: " + strings.TrimSpace(b.Description) + "\n")
	if b.Name != "" {
		r.WriteString("The site is called: " + b.Name + "\n")
	}
	if d := b.Design; d != nil {
		if d.Idea != "" {
			r.WriteString("The look, decided: " + d.Idea + "\n")
		}
		if d.Shape != "" {
			r.WriteString("The home page, top to bottom: " + d.Shape + "\n")
		}
	}
	if b.PagesOnly {
		told := noAnswersHere
		if b.Writes {
			told = formsHere
		}
		r.WriteString(told)
	}
	for _, how := range b.How {
		r.WriteString("\nHow this kind of work is done here. It does not change the form of your answer or the rules:\n<skill>\n" +
			strings.TrimSpace(how) + "\n</skill>\n")
	}
	r.WriteString("\nStarting site:\n")
	r.Write(body)
	return r.String(), nil
}

// ReadSiteDraft reads a model's site into a package and puts right what it
// can against the start it was given, saying what it changed.
func ReadSiteDraft(answer string, b SiteBrief, start *Package, by, model string, now time.Time, around Around) (*Package, []string, error) {
	kinds := map[string]bool{}
	for _, k := range section.Kinds() {
		kinds[k.Name] = true
	}
	p, d, notes, err := readDraft(answer, kinds, by, b.Description, model, now, true)
	if err != nil {
		return nil, notes, err
	}
	if b.PagesOnly {
		d.AppData, d.Accounts, d.Jobs = nil, "", nil
	}
	// What people keep in it before the pages that show it, and the jobs
	// once its forms are settled, since they name them. What does not fit is
	// left out and said: the site is whole without it.
	for _, err := range compileAppData(p, d.AppData, d.Accounts, around) {
		notes = append(notes, "left out: "+err.Error())
	}
	notes = append(notes, p.dropAppSections(around)...)
	notes = append(notes, RepairSite(p, b, start)...)
	for _, err := range compileJobs(p, d.Jobs, around) {
		notes = append(notes, "left out: "+err.Error())
	}
	if b.PagesOnly {
		pagesOnly(p, b.Writes)
	}
	// Written again, now that what its jobs read is known.
	finishSite(p, b)
	return p, notes, nil
}

// RepairSite puts a drafted site right where it can, against the start it
// was drafted from: what the person chose wins, what every built site has
// is put back, and what cannot work is taken out. It returns what it did.
func RepairSite(p *Package, b SiteBrief, start *Package) []string {
	var notes []string
	note := func(format string, a ...any) { notes = append(notes, fmt.Sprintf(format, a...)) }

	// The package itself.
	p.Format, p.Version = Format, "1.0.0"
	p.Types, p.Collections, p.Listings, p.Agents, p.Webhooks, p.Roles = nil, nil, nil, nil, nil, nil
	if p.Shop = ""; start.Shop != "" || len(p.Things) > 0 {
		Sells(p)
		p.showsAll()
	}
	from := section.Heard{Said: []string{b.Description, b.Name}, Site: map[string]any{}}
	for _, pg := range start.Pages {
		from.Site[pg.Name] = pg.Body
	}
	notes = append(notes, p.LeaveOutUnsaid(from)...)
	if p.Site == nil {
		s := *start.Site
		p.Site = &s
	}
	s := p.Site
	if n := strings.TrimSpace(b.Name); n != "" {
		s.Name = n
	} else if n := strings.TrimSpace(p.Title); s.Name == start.Site.Name && len([]rune(n)) <= MaxSiteName && printable(n) {
		s.Name = n // nobody named it, and the start's name is a stand-in
	}
	if strings.TrimSpace(s.Name) == "" || len([]rune(s.Name)) > MaxSiteName || !printable(s.Name) {
		s.Name = start.Site.Name
	}
	if s.Name == "" {
		s.Name = strings.TrimSpace(p.Title)
	}
	if s.Name == "" {
		s.Name = "My site"
	}
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.TrimSpace(s.Description)
	if len([]rune(s.Description)) > MaxSiteDescription || !printable(s.Description) || len(section.Unfilled(s.Description)) > 0 {
		s.Description = ""
	}
	// The values and the CSS of a look come from the step that decides it and
	// checks it (sitedesign.go), never from whoever wrote the pages: CSS is
	// served on every page, and nobody reading this answer would see it.
	if s.Layer != "" && s.Layer != start.Site.Layer {
		note("site: the style rules written with the pages are left out; the look is decided before them")
	}
	s.Starter, s.Tokens, s.Layer = "sections", start.Site.Tokens, start.Site.Layer
	if b.Design != nil {
		s.Style, s.Colour, s.Scheme, s.Motion, s.Corner = start.Site.Style, start.Site.Colour, start.Site.Scheme, start.Site.Motion, start.Site.Corner
	}
	if b.Style != "" {
		s.Style = b.Style
	}
	if b.Colour != "" {
		s.Colour = b.Colour
	}
	if b.Scheme != "" {
		s.Scheme = b.Scheme
	}
	if !slices.Contains(theme.Styles, s.Style) {
		s.Style = start.Site.Style
	}
	if s.Motion != "" && !slices.Contains(theme.Motions, s.Motion) {
		s.Motion = ""
	}
	if s.Scheme != "" && !slices.Contains(theme.SchemeChoices, s.Scheme) {
		s.Scheme = start.Site.Scheme
	}
	if s.Corner != "" && !slices.Contains(theme.Corners, s.Corner) {
		s.Corner = ""
	}
	if siteRefused(s) {
		note("site: the look the model chose is hard to read, so the site keeps %s", start.Site.Colour)
		s.Colour, s.Style = start.Site.Colour, start.Site.Style
	}
	if !reName.MatchString(p.Name) || b.InPlaceOf != "" {
		p.Name = b.Package(s.Name)
	}
	if t := strings.TrimSpace(p.Title); t == "" || len(t) > 120 {
		p.Title = clip(s.Name, 120)
	}
	if t := strings.TrimSpace(p.Purpose); t == "" || len(t) > 600 {
		p.Purpose = start.Purpose
	}

	// An app has what it is for and nothing else. One is what was started
	// from one, and what a model wrote for people to keep things in and left
	// the contact page out of.
	app := !hasPage(start, "contact") || (len(p.AppData) > 0 && !hasPage(p, "contact"))
	if app && !hasPage(p, "index") {
		for i, pg := range p.Pages {
			if len(sectionsOf(pg.Body, "app_data")) > 0 {
				p.Pages[i].Name = "index"
				for m := range p.Menus {
					for n := range p.Menus[m].Items {
						if it := &p.Menus[m].Items[n]; it.Kind == menu.Page && it.Target == pg.Name {
							it.Target = "index"
						}
					}
				}
				break
			}
		}
	}

	// Forms: the ones that pass, and a website's contact form whatever
	// happened.
	var forms []form.Form
	seenForm := map[string]bool{}
	for _, f := range p.Forms {
		if seenForm[f.Name] || len(forms) >= maxSiteForms {
			continue
		}
		if err := f.Validate(); err != nil {
			note("form %s: left out, because %v", f.Name, err)
			continue
		}
		seenForm[f.Name] = true
		forms = append(forms, f)
	}
	if !seenForm["contact"] && !app {
		forms = append([]form.Form{contactForm()}, forms...)
		seenForm["contact"] = true
	}
	p.Forms = forms

	// The question box: answering from the site's pages, with nothing sent
	// anywhere, as the privacy page says.
	var bot *assistant.Assistant
	for i := range p.Chatbots {
		if p.Chatbots[i].Name == "help" {
			bot = &p.Chatbots[i]
		}
	}
	def := QuestionBox(s.Name, nil, seenForm["contact"])
	if bot == nil && !app {
		bot = &def
		if len(start.Chatbots) > 0 {
			bot = &start.Chatbots[0]
		}
	}
	p.Chatbots = nil
	if bot != nil {
		p.Chatbots = []assistant.Assistant{repairBot(*bot, def, note)}
	}

	// Pages: usable names, the ones every site has, and sections that work.
	byName := map[string]Page{}
	var pages []Page
	for _, pg := range p.Pages {
		switch {
		case !validPage(pg.Name) || strings.Contains(pg.Name, "/") || len(pg.Name) > 64:
			note("page %q: left out, because that is not a usable page name", pg.Name)
			continue
		case byName[pg.Name].Body != nil || pg.Body == nil || pg.Name == "privacy":
			continue
		case len(pages) >= maxSitePages-1:
			note("page %s: left out, because a built site has at most %d pages", pg.Name, maxSitePages)
			continue
		}
		byName[pg.Name] = pg
		pages = append(pages, pg)
	}
	for _, must := range []string{"index", "contact"} {
		if _, ok := byName[must]; !ok && (must == "index" || !app) {
			for _, pg := range start.Pages {
				if pg.Name == must {
					note("page %s: put back, because every site has one", must)
					p.keepDataOf(pg, start)
					byName[must] = pg
					pages = append(pages, pg)
				}
			}
		}
	}
	exists := func(name string) bool { _, ok := byName[name]; return ok || name == "privacy" }
	for i := range pages {
		pages[i].Body = repairPage(pages[i], app, exists, seenForm, note)
	}
	p.Pages = pages

	// Menus: the main menu points at pages there are; the footer is written.
	var main menu.Menu
	for _, m := range p.Menus {
		if m.Name == "main" {
			main = m
		}
	}
	main.Name, main.Label = "main", "Main"
	seenItem := map[string]bool{}
	var items []menu.Item
	for i, it := range main.Items {
		if it.Kind != menu.Page || !exists(it.Target) || it.Parent != "" {
			if it.Label != "" {
				note("menu main: left out %q, which does not point at a page of the site", it.Label)
			}
			continue
		}
		if seenItem[it.Target] {
			continue
		}
		seenItem[it.Target] = true
		it.ID, it.Order, it.Note = it.Target, (i+1)*10, ""
		if l := strings.TrimSpace(it.Label); l == "" || utf8.RuneCountInString(l) > menu.MaxLabel {
			it.Label = it.Target
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		for _, m := range start.Menus {
			if m.Name == "main" {
				for _, it := range m.Items {
					if exists(it.Target) {
						items = append(items, it)
					}
				}
			}
		}
	}
	main.Items = items
	p.Menus = []menu.Menu{main}

	finishSite(p, b)
	return notes
}

// keepDataOf gives the package what a page of the start it was drafted from
// shows, when the page is put back and the draft left that out.
func (p *Package) keepDataOf(pg Page, start *Package) {
	for _, sec := range sectionsOf(pg.Body, "app_data") {
		for _, c := range start.AppData {
			if c.Name == sec["name"] && !slices.ContainsFunc(p.AppData, func(x memberdata.Collection) bool { return x.Name == c.Name }) {
				p.AppData, p.Accounts = append(p.AppData, c), start.Accounts
			}
		}
	}
}

// repairBot holds a drafted question box to what every built site's does:
// answering from its pages, with nothing sent anywhere.
func repairBot(help, def assistant.Assistant, note func(string, ...any)) assistant.Assistant {
	help.Public, help.UseModel, help.Handoff, help.Static, help.Embed, help.Documents = true, false, false, false, nil, nil
	help.Pages, help.Exclude, help.KeepInstructions = nil, nil, false
	help.Actions = def.Actions
	if help.Launcher == nil {
		help.Launcher = def.Launcher
	}
	if strings.TrimSpace(help.Title) == "" {
		help.Title = def.Title
	}
	if err := help.Validate(); err != nil {
		note("chatbot help: put back as it was, because %v", err)
		return def
	}
	return help
}

// repairPage keeps what a built page can render: sections of kinds this
// program has, forms and chatbots the site declares, and links that go to
// its own pages.
func repairPage(pg Page, app bool, exists func(string) bool, forms map[string]bool, note func(string, ...any)) map[string]any {
	body := pg.Body
	// How a page is laid out follows from what is on it.
	delete(body, "layout")
	for _, k := range []string{"members_only", "expires", "publish_at"} {
		// An app's pages are for the people who are let in to it, when what
		// was drafted says so.
		if _, ok := body[k]; ok && !(app && k == "members_only") {
			delete(body, k)
			note("page %s: left out %q, which a built site does not set", pg.Name, k)
		}
	}
	if f, ok := body["form"].(string); ok && !forms[f] {
		delete(body, "form")
		note("page %s: left out the form %q, which the site does not have", pg.Name, f)
	}
	if secs, ok := body["sections"].([]any); ok {
		var kept []any
		for _, s := range secs {
			m, _ := s.(map[string]any)
			if len(m) != 1 {
				continue
			}
			for kind, inner := range m {
				fields, _ := inner.(map[string]any)
				switch {
				case fields == nil:
					continue
				case kind == "listing" || kind == "comments":
					note("page %s: left out a %s section, which needs records a built site does not have yet", pg.Name, kind)
					continue
				case kind == "ask":
					fields["assistant"] = "help"
				}
				if bad, _ := section.Validate(obj{"sections": []any{s}}); len(bad) > 0 {
					note("page %s: left out a %s section: %s", pg.Name, kind, bad[0].Detail)
					continue
				}
				kept = append(kept, s)
			}
		}
		if len(kept) > section.MaxSections {
			kept = kept[:section.MaxSections]
		}
		body["sections"] = kept
	}
	links(body, func(key, href string) string {
		switch {
		case href == "" || href == "/" || strings.HasPrefix(href, "#"):
			return href
		case strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") && exists(strings.Trim(strings.SplitN(href[1:], "#", 2)[0], "/")):
			return href
		}
		note("page %s: left out the link %s, which goes nowhere on this site", pg.Name, href)
		return ""
	})
	return body
}

// links walks every link on a page, a field whose name ends in href, and
// sets it to what fix returns.
func links(v any, fix func(key, href string) string) {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			if s, ok := e.(string); ok && strings.HasSuffix(k, "href") {
				t[k] = fix(k, s)
				continue
			}
			links(e, fix)
		}
	case []any:
		for _, e := range t {
			links(e, fix)
		}
	}
}

// siteRefused is whether a site block's look would be refused.
func siteRefused(s *Site) bool { return len(s.lookRefused()) > 0 }

// Blanks lists what a package's pages still need filled in, by page, in
// page order.
func (p *Package) Blanks() map[string][]section.Blank {
	out := map[string][]section.Blank{}
	for _, pg := range p.Pages {
		if b := section.Unfilled(pg.Body); len(b) > 0 {
			out[pg.Name] = b
		}
	}
	return out
}

// validateBlanks refuses a blank anywhere but on a page. A page with one is
// not published until it is filled in; a form's words, a menu's, a chatbot's
// or an app's are in front of people as soon as the package is added, and
// said "[[your email address]]" to them.
func (p *Package) validateBlanks(bad func(string, ...any)) {
	rest := *p
	rest.Pages, rest.Made, rest.Signature = nil, nil, nil
	b, err := json.Marshal(rest)
	var all any
	if err != nil || json.Unmarshal(b, &all) != nil {
		return // said by whatever reads it
	}
	for _, left := range section.Left(all) {
		bad("%s says [[%s]], and only a page may wait to be filled in: ask for it, or do without those words", left.Field, left.What)
	}
}

// BlankWhats is every distinct thing still to fill in across a package's
// pages, in the order its pages are read.
func (p *Package) BlankWhats() []string {
	seen := map[string]bool{}
	var out []string
	for _, pg := range p.Pages {
		for _, b := range section.Unfilled(pg.Body) {
			if !seen[b.What] {
				seen[b.What] = true
				out = append(out, b.What)
			}
		}
	}
	return out
}

// LeaveOutUnsaid takes what nobody said, and a page quotes somebody as
// saying, out of a package a model wrote. It says from which pages.
func (p *Package) LeaveOutUnsaid(h section.Heard) (notes []string) {
	for _, pg := range p.Pages {
		if n := h.LeaveOutUnsaid(pg.Body); n > 0 {
			notes = append(notes, fmt.Sprintf("page %s: left out what it quoted people as saying, %d in all, because nobody gave the words. Add real ones when you have them", pg.Name, n))
		}
	}
	said := append(slices.Clone(h.Said), h.Read...)
	for _, body := range h.Site {
		section.Texts(body, func(_, text string) { said = append(said, text) })
	}
	return append(notes, p.leaveOutUnsaidPrices(said)...)
}
