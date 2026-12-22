export namespace wall {
	
	export class Card {
	    port: number;
	    card: number;
	    x: number;
	    y: number;
	    w: number;
	    h: number;
	    health: string;
	    temperature?: number;
	    voltage?: number;
	    module: string;
	    chip: string;
	    scan: string;
	    config: string;
	    configError: string;
	    fileMatch: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Card(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.port = source["port"];
	        this.card = source["card"];
	        this.x = source["x"];
	        this.y = source["y"];
	        this.w = source["w"];
	        this.h = source["h"];
	        this.health = source["health"];
	        this.temperature = source["temperature"];
	        this.voltage = source["voltage"];
	        this.module = source["module"];
	        this.chip = source["chip"];
	        this.scan = source["scan"];
	        this.config = source["config"];
	        this.configError = source["configError"];
	        this.fileMatch = source["fileMatch"];
	    }
	}
	export class Change {
	    what: string;
	    from: string;
	    to: string;
	
	    static createFrom(source: any = {}) {
	        return new Change(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.what = source["what"];
	        this.from = source["from"];
	        this.to = source["to"];
	    }
	}
	export class ConfigFile {
	    name: string;
	    module: string;
	    chip: string;
	    scan: string;
	    w: number;
	    h: number;
	
	    static createFrom(source: any = {}) {
	        return new ConfigFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.module = source["module"];
	        this.chip = source["chip"];
	        this.scan = source["scan"];
	        this.w = source["w"];
	        this.h = source["h"];
	    }
	}
	export class Device {
	    id: string;
	    via: string;
	    model: string;
	    serial: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new Device(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.via = source["via"];
	        this.model = source["model"];
	        this.serial = source["serial"];
	        this.name = source["name"];
	    }
	}
	export class History {
	    lo: number;
	    hi: number;
	    series: number[][];
	
	    static createFrom(source: any = {}) {
	        return new History(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.lo = source["lo"];
	        this.hi = source["hi"];
	        this.series = source["series"];
	    }
	}
	export class LogEntry {
	    time: string;
	    text: string;
	    level: string;
	
	    static createFrom(source: any = {}) {
	        return new LogEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.time = source["time"];
	        this.text = source["text"];
	        this.level = source["level"];
	    }
	}
	export class State {
	    phase: string;
	    problem: string;
	    device?: Device;
	    devices: Device[];
	    scanning: boolean;
	    firmware: string;
	    width: number;
	    height: number;
	    layoutKnown: boolean;
	    cards: Card[];
	    screen: string;
	    brightness: number;
	    fading: boolean;
	    colorTemp: string;
	    kelvin: number;
	    red: number;
	    green: number;
	    blue: number;
	    pattern: string;
	    gamma: number;
	    ports: number;
	    applying: boolean;
	    job: string;
	    checking: boolean;
	    check: string;
	    file?: ConfigFile;
	    identify: string;
	    unsaved: boolean;
	    saved: boolean;
	    saving: boolean;
	    config: boolean;
	    changes: Change[];
	    log: LogEntry[];
	
	    static createFrom(source: any = {}) {
	        return new State(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.phase = source["phase"];
	        this.problem = source["problem"];
	        this.device = this.convertValues(source["device"], Device);
	        this.devices = this.convertValues(source["devices"], Device);
	        this.scanning = source["scanning"];
	        this.firmware = source["firmware"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.layoutKnown = source["layoutKnown"];
	        this.cards = this.convertValues(source["cards"], Card);
	        this.screen = source["screen"];
	        this.brightness = source["brightness"];
	        this.fading = source["fading"];
	        this.colorTemp = source["colorTemp"];
	        this.kelvin = source["kelvin"];
	        this.red = source["red"];
	        this.green = source["green"];
	        this.blue = source["blue"];
	        this.pattern = source["pattern"];
	        this.gamma = source["gamma"];
	        this.ports = source["ports"];
	        this.applying = source["applying"];
	        this.job = source["job"];
	        this.checking = source["checking"];
	        this.check = source["check"];
	        this.file = this.convertValues(source["file"], ConfigFile);
	        this.identify = source["identify"];
	        this.unsaved = source["unsaved"];
	        this.saved = source["saved"];
	        this.saving = source["saving"];
	        this.config = source["config"];
	        this.changes = this.convertValues(source["changes"], Change);
	        this.log = this.convertValues(source["log"], LogEntry);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

