# Requests the stand-in received, per scenario

## keep all 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
POST /api/v1/session/customers/kim/delete {}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## keep all 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
POST /api/v1/session/customers/kim/delete {}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## mixed 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services, GET /api/v1/server
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/03aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups {}
GET /api/v1/server
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"alpha.example.com","expected_revision":3}
POST /api/v1/session/customers/alice/delete {}

## mixed 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services, GET /api/v1/server
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/03aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups {}
GET /api/v1/server
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"alpha.example.com","expected_revision":3}
POST /api/v1/session/customers/alice/delete {}

## backup fails 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services, GET /api/v1/server
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/06aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/06aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/06aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups {}
GET /api/v1/server
GET /api/v1/websites/sites/06aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups

## refused midway 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/09aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d1.example.com","expected_revision":3}
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d2.example.com","expected_revision":3}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## refused then Try again 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/09aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d1.example.com","expected_revision":3}
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d2.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d2.example.com","expected_revision":4}
GET /api/v1/websites/sites/09aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/09aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d3.example.com","expected_revision":3}
POST /api/v1/session/customers/dave/delete {}

## not known 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e1.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e2.example.com","expected_revision":3}
POST /api/v1/session/customers/erin/delete {}

## not known 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e1.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e2.example.com","expected_revision":3}
POST /api/v1/session/customers/erin/delete {}

## login refused 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
POST /api/v1/session/customers/fay/delete {}
GET /api/v1/websites/sites
GET /api/v1/session/customers
POST /api/v1/session/customers/fay/delete {}

## no websites 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
POST /api/v1/session/customers/empty/delete {}

## typed wrong 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups

## keyboard 1 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
POST /api/v1/session/customers/kbd/delete {}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## keyboard 2 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
POST /api/v1/session/customers/kbd/delete {}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## keyboard 3 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
POST /api/v1/session/customers/kbd/delete {}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## keyboard 4 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
POST /api/v1/session/customers/kbd/delete {}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## keyboard 5 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0daaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"keys.example.com","expected_revision":3}
POST /api/v1/session/customers/kbd/delete {}
GET /api/v1/session/customers
GET /api/v1/websites/sites

## partly deleted 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d1.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers

## partly deleted 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"d1.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers

## lost then 404 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e1.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e1.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e2.example.com","expected_revision":3}
POST /api/v1/session/customers/erin/delete {}

## login already removed 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
POST /api/v1/session/customers/fay/delete {}
GET /api/v1/session/customers

## changed before start 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers

## changed before start 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/07aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/08aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers

## changed before Try again 1440
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites/0baaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e1.example.com","expected_revision":3}
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
POST /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/delete {"confirm_domain":"e1.example.com","expected_revision":3}
POST /api/v1/session/customers/erin/delete {}

## backup reads fail 390
unanswered: GET /api/v1/platform, GET /api/v1/server, GET /api/v1/services, GET /api/v1/server, GET /api/v1/server
GET /api/v1/platform
GET /api/v1/server
GET /api/v1/services
GET /api/v1/host-contact
GET /api/v1/session/customers
GET /api/v1/websites/sites
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/websites/sites
GET /api/v1/session/customers
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/server
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
GET /api/v1/server
GET /api/v1/websites/sites/0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/backups
