## MODIFIED Requirements

### Requirement: R-ADD01 Supported links only
A pasted link MUST come from TopCV, VietnamWorks, JobOKO, CareerLink or Facebook (the site or a subdomain), or be an individual Nghiên AI job at `nghien.ai/v/<slug>`. Other links SHALL be refused with a message naming the supported sites and asking for the job's text instead. Content that does not start with an http(s) link SHALL be read as pasted job text, with source `paste`.

#### Scenario: Link from an unsupported site
- **WHEN** the user pastes a link from a site that is not in the supported list
- **THEN** nothing is added
- **AND** the error names TopCV, VietnamWorks, JobOKO, CareerLink, Nghiên AI and Facebook and suggests pasting the job's text

#### Scenario: Plain job text
- **WHEN** the user pastes a job description with no leading link
- **THEN** a job is added from the text with discovery source `paste`

#### Scenario: Individual Nghiên AI job
- **WHEN** a user pastes an Nghiên AI job with tracking parameters
- **THEN** BraveDuck reads the public posting and uses the same canonical job link and source as discovery

#### Scenario: Search page
- **WHEN** someone pastes `https://nghien.ai/viec-lam?page=2` as one job
- **THEN** no job is saved and the user is directed to an individual job link or the site's crawler
