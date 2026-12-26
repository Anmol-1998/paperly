package httpserver

import "net/http"

type infoSection struct {
	Heading    string
	Paragraphs []string
	Bullets    []string
}

type infoPage struct {
	Heading  string
	Intro    string
	Sections []infoSection
}

func (s *Server) privacy(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "info.html", pageData{
		Title:       "Privacy policy — " + s.cfg().Name,
		Description: "How " + s.cfg().Name + " handles account, order, and support information.",
		Data: infoPage{
			Heading: "Privacy policy",
			Intro:   "This policy explains the information used to operate your account and fulfil your orders.",
			Sections: []infoSection{
				{Heading: "Information we use", Paragraphs: []string{"We use your name, email address, password hash, delivery details, cart contents, order history, and security/session information to provide the store and protect accounts."}},
				{Heading: "Payments", Paragraphs: []string{"Online payments are handled by Razorpay. Your card, UPI, and bank details go straight to Razorpay and are never stored by this shop. We keep the payment reference so we can match and refund payments."}},
				{Heading: "Retention and requests", Paragraphs: []string{"We retain information for fulfilment, support, accounting, security, and legal obligations. Contact the store to request access, correction, or deletion where applicable."}},
				{Heading: "Contact", Paragraphs: []string{"For privacy questions, contact " + s.cfg().SupportEmail + "."}},
			},
		},
	})
}

func (s *Server) terms(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "info.html", pageData{
		Title:       "Terms — " + s.cfg().Name,
		Description: "Terms for using the " + s.cfg().Name + " storefront.",
		Data: infoPage{
			Heading: "Terms of service",
			Intro:   "By using this storefront, you agree to provide accurate information and use the service lawfully.",
			Sections: []infoSection{
				{Heading: "Orders and availability", Paragraphs: []string{"An order is subject to product availability, address validation, pricing review, and payment confirmation where applicable. We may contact you if an order cannot be fulfilled."}},
				{Heading: "Prices and content", Paragraphs: []string{"Prices, stock, imagery, and product descriptions should be reviewed and approved by the business before launch. Demonstration catalogue data must not be treated as final commercial content."}},
				{Heading: "Acceptable use", Paragraphs: []string{"Do not attempt to bypass access controls, interfere with the service, submit malicious content, or use another customer’s account."}},
				{Heading: "Questions", Paragraphs: []string{"Contact " + s.cfg().SupportEmail + " during " + s.cfg().SupportHours + "."}},
			},
		},
	})
}

func (s *Server) shippingReturns(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "info.html", pageData{
		Title:       "Shipping and returns — " + s.cfg().Name,
		Description: "Shipping, cancellation, and returns information for " + s.cfg().Name + ".",
		Data: infoPage{
			Heading: "Shipping and returns",
			Intro:   "Delivery and return rules must match the client’s approved fulfilment policy before public launch.",
			Sections: []infoSection{
				{Heading: "Delivery", Paragraphs: []string{"The storefront currently applies the configured delivery charge at checkout and shows free delivery at the configured threshold. Delivery zones, estimated dates, taxes, and courier hand-off rules require client confirmation."}},
				{Heading: "Cancellations", Paragraphs: []string{"Request a cancellation as soon as possible by contacting " + s.cfg().SupportEmail + ". Orders already handed to a courier may follow a different process."}},
				{Heading: "Returns and refunds", Paragraphs: []string{"Return eligibility, damaged-item evidence, timelines, replacement rules, and refunds must be replaced with the client-approved policy before launch."}},
				{Heading: "Support", Paragraphs: []string{"Contact " + s.cfg().SupportEmail + " during " + s.cfg().SupportHours + "."}},
			},
		},
	})
}

func (s *Server) contact(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "info.html", pageData{
		Title:       "Contact — " + s.cfg().Name,
		Description: "Contact the " + s.cfg().Name + " support team.",
		Data: infoPage{
			Heading: "Contact us",
			Intro:   "We’re here to help with product questions, orders, delivery, and returns.",
			Sections: []infoSection{
				{Heading: "Customer support", Paragraphs: []string{s.cfg().SupportEmail, s.cfg().SupportHours}},
				{Heading: "Business address", Paragraphs: []string{s.cfg().BusinessName, s.cfg().BusinessAddress}},
			},
		},
	})
}
