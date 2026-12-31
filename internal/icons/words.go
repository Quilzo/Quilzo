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

// Words is what an icon is called in everyday words, "" for one not in the set.
func Words(name string) string { return words[name] }
