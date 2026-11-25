# Where to find a paper's text, data and code

## Text

- `codeflower-audit init` tries Europe PMC full text (JATS XML, best: figure captions and the data
  availability section are marked up) and the open-access PDF OpenAlex knows.
- Supplements of a PMC paper: `https://www.ebi.ac.uk/europepmc/webservices/rest/PMCID/supplementaryFiles`
  (a zip). Otherwise the journal's page; behind a paywall, ask the user.
- Preprints: arXiv (`https://arxiv.org/abs/ID`, PDF at `/pdf/ID`), bioRxiv/medRxiv
  (`https://api.biorxiv.org/details/biorxiv/DOI`). A preprint's version may differ from the paper:
  audit the published version and note which one you read.

## Data

| Lead | Where |
|---|---|
| GSE… (GEO) | `https://www.ncbi.nlm.nih.gov/geo/query/acc.cgi?acc=GSE…`; supplementary files under `https://ftp.ncbi.nlm.nih.gov/geo/series/GSEnnn/GSE…/suppl/` |
| SRP/SRR/PRJNA (SRA), ERP/ERR/PRJEB (ENA) | ENA's file report gives direct FASTQ URLs: `https://www.ebi.ac.uk/ena/portal/api/filereport?accession=…&result=read_run&fields=fastq_ftp,fastq_md5` |
| E-MTAB… (ArrayExpress/BioStudies) | `https://www.ebi.ac.uk/biostudies/arrayexpress/studies/E-…` |
| PXD… (PRIDE) | `https://www.ebi.ac.uk/pride/archive/projects/PXD…` |
| EGA, dbGaP | controlled access: record it, ask the user whether they have approval; usually `blocked` |
| Zenodo, figshare, Dryad DOIs | the record's API lists files with checksums: `https://zenodo.org/api/records/ID` |

Prefer the most processed public data that still makes the target meaningful, and record the
starting point honestly. Raw-to-result is better evidence; processed-to-result is often what is
feasible.

## Code

- GitHub: the licence via `https://api.github.com/repos/OWNER/REPO/license`; pin a commit (the one
  nearest the publication date, or the tagged release the paper cites) and download
  `https://codeload.github.com/OWNER/REPO/tar.gz/COMMIT` through the data manifest with its sha256.
- Zenodo-archived code (a software DOI) is better than a moving GitHub branch: use it when the paper
  cites one.
- Code Ocean capsules and Docker images: note them as artefacts; reuse the environment description,
  not the image.

## Hosts in an isolated sandbox

With network isolation, these presets cover the usual hosts: `@literature` (doi.org, Crossref,
OpenAlex, Europe PMC, Zenodo, figshare, arXiv, bioRxiv), `@github`, `@ncbi`, `@ebi`. `codeflower sandbox
--audit DOI` adds them to a new project's allowlist; otherwise ask the user to (the codeflower-network
skill).
